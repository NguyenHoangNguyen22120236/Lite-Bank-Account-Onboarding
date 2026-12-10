# Retry, delivery, and failure policy

PR 09 uses direct Main BE-to-Temporal SDK communication. StartApplication persists
first, then uses the caller context capped at three seconds to ensure startup.
There is no application retry loop, outbox, dispatcher, delivery table, or
background recovery. Retry failed or uncertain startup with the same request_id.
PR 10 adds TermsAccepted delivery after commit; PR 11 adds IdentitySubmitted. Human review
Updates follow the PR 17 review policy below; expiration remains outside scope.
PR 14 adds identity
verification and conditional status persistence Activities. PR 16 adds sanctions
screening and reuses the same status Activity and policies.

## Outcome rules

PR 23 retains these retry/deadline rules while adding a shared task-queue dispatch
limit (initially ten Activity attempts/second), bounded instance concurrency and
Temporal-managed scale-to-zero. Eager Activities are disabled. Queue limits include
provider and persistence Activities and retries. Rate limits do not extend the
60-second total budget: backlog and cold starts can exhaust it. Measure those
boundaries in the [load suite](../worker-load-testing.md) before accepting rollout;
do not automatically raise deadlines, reset histories or restart terminal records.
All workers polling the same queue must agree on the rate. Cloud instance scaling
and queue throttling do not provide an exact downstream RPC quota.

Business negatives are not technical errors: identity mismatch rejects; sanctions
match requires human review; banker rejection rejects. Transient failures retry
before any terminal classification. FAILED_TECHNICAL is terminal, not resumable.
Never automatically restart a terminal application or configure workflow execution
retries that repeat the lifecycle. A new customer attempt needs a new request_id.

PR 14 sets verification/status Activities, also reused by PR 16 screening, to a
10-second StartToCloseTimeout and 60-second ScheduleToCloseTimeout.
Temporal retries at a 1-second initial interval, 2.0
backoff coefficient, 10-second maximum interval, and 3 maximum attempts. The total
budget includes queueing and attempts; each verification attempt includes both
identity lookup and verification RPCs. Each screening attempt likewise includes
identity lookup and the sanctions RPC. Delivery alert and review overdue thresholds
remain future decisions. Startup remains tied to the original request.

Unavailable, ResourceExhausted, DeadlineExceeded, Internal and unknown transport
errors retry within this budget. InvalidArgument, NotFound, AlreadyExists,
FailedPrecondition, Unauthenticated, PermissionDenied and Unimplemented are
nonretryable reconciliation/configuration failures. Missing identity or inconsistent
successful responses are nonretryable. Cancellation propagates without terminal
classification. Business verified=false and clear=false are successful results,
never retry errors.

After exhausted transient verification retries or an Activity timeout, PR 14 may
conditionally persist FAILED_TECHNICAL from pending verification: verification is
read-only and has no persisted external side effect. Other nonretryable failures
fail the workflow for reconciliation without a terminal business write. Confirmed
technical-failure persistence still ends the workflow with a sanitized failure.

PR 16 applies the same rule to read-only sanctions screening: eligible exhausted
transient failures or Activity timeouts may conditionally persist FAILED_TECHNICAL
from PENDING_SANCTIONS_SCREENING. Successful persistence ends with sanitized
SanctionsFailedTechnical; nonretryable screening errors fail with
SanctionsReconciliation without a business write. Cancellation propagates without
terminal classification. clear=true persists APPROVED; clear=false persists
PENDING_HUMAN_REVIEW. PR 17 persists APPROVED terminally with completed_at and closes
after confirmation; only the human-review path continues waiting.

Status persistence is separate from verification and screening. Every retry uses
the identical application ID, expected status, target status and rejection metadata.
Retrying a lost response therefore cannot repeat completed verification/screening
or overwrite newer state. Exhausted or conflicting status persistence fails with
StatusPersistenceUnresolved; the database outcome remains unconfirmed. Never
replace an uncertain rejection, pending-sanctions, approval, or human-review write
with FAILED_TECHNICAL. Failure to persist FAILED_TECHNICAL also remains unresolved.
Recovery is operational; no
automatic reconciliation, reset, or closed-workflow restart is introduced.
A committed application remains even if startup or the response fails.

## Operation-specific handling

| Operation/condition | Target behavior |
|---|---|
| Database transaction fails | No intentional Temporal delivery; rollback related aggregate data |
| Commit result is uncertain | Resolve by stable request/action identity; do not assume rollback or send uncommitted data |
| Crash after commit, before delivery | Application can remain without a workflow until same-request StartApplication retry |
| Start accepted, response lost | Retry StartApplication with the same request_id; resolve the same application_id |
| Startup pending while customer acts | Terms may commit before delivery fails; retry StartApplication with original request_id, then replay AcceptTerms |
| Duplicate/reordered Signal | Retain facts; guard phase and prerequisites; no repeated transition |
| Signal target missing or closed | FailedPrecondition; reconcile workflow startup/history; no SignalWithStart or automatic restart |
| Workflow already closed | Compare persisted outcome; return reconciliation error for incompatible state; never recreate retained closed executions |
| Worker offline/restarted | Server retains accepted history; durable waits resume when compatible worker returns |
| Review Update timeout after acceptance | Retry same review_request_id/payload; return durable result |
| Review persistence Activity retry | Same audit/request identity; no overwrite of accepted competing review |
| Status Activity response lost | Replay succeeds only while current target and rejection metadata match; further progression returns FailedPrecondition and preserves newer state |
| Workflow fails, times out, cancels, or terminates abnormally | Recovery reconciles persisted state/external effects; persist terminal technical failure only when safe |

The PostgreSQL commit and Temporal start are not atomic. A failed commit produces
no intentional start; an uncertain commit is resolved on same-request retry. A
process crash after commit can leave the application stranded without retry.
Temporal may accept a request whose acknowledgment is lost. Stable IDs and the
adapter's USE_EXISTING/REJECT_DUPLICATE policies reconcile retained executions.

Startup never changes application status or timestamps. Unavailable maps to
Unavailable; canceled/deadline errors retain their RPC codes. Unknown startup
errors map to sanitized Internal. Closed unsuccessful execution or inconsistent
business/workflow state maps to FailedPrecondition. Current code accepts a completed
execution with persisted APPROVED, COMPLETED or REJECTED. Legacy record
compatibility is preserved. Concurrent terminal state
after an unsuccessful closure is returned unchanged. Terminal replays skip Temporal.

No durable startup marker is persisted. Deduplication depends on retained Temporal
history for nonterminal records: missing history needs operational reconciliation
before retry. Terminal database state blocks ordinary terminal replay. A stale
in-flight start cannot be atomic with a concurrent terminal write. PR 14 business
writes use conditional status transitions and do not change startup deduplication.

## Customer-action delivery (PR 10 terms, PR 11 identity)

After a successful WithinTx return, AcceptTerms calls TermsAcceptedSignaler.
Exact nonterminal replay sends the same event without rewriting business data;
exact terminal replay returns success without delivery. Validation and transaction
errors, including uncertain commit, make no intentional Signal call. Replay the
same application_id and exact term_id to resolve persistence and retry delivery.

SignalWorkflow uses the caller context capped at three seconds, Workflow ID equal
to application_id, and empty Run ID. There is no service retry loop. Transient
Unavailable/Internal/ResourceExhausted map to sanitized Unavailable. Missing/closed
targets and FailedPrecondition map to reconciliation FailedPrecondition; unknown
failures map to Internal. Cancellation/deadline retain their codes. Never infer
rollback from an error after commit, including a lost acknowledgment.

A crash between commit and delivery can strand the workflow until exact AcceptTerms
replay. If startup never happened, first retry StartApplication with its original
request_id; lost history or incompatible closure needs operational reconciliation.
Neither API automatically restarts closed runs. No autonomous delivery is promised.

The Signal name supplies type; version=1 and deterministic event_id accompany
application_id and term_id as a committed composite reference (see architecture.md).
Early delivery is buffered. The terms wait returns after the first valid event;
later duplicates remain buffered without repeating that step. The workflow waits
for IdentitySubmitted next, then runs PR 14 identity processing once both gates pass.

SubmitIdentity follows the same delivery policy using IdentitySubmittedSignaler
after successful WithinTx. Exact nonterminal replay resends without business
writes; terminal replay skips delivery. Validation/transaction/uncertain commit
errors make no intentional Signal call. Delivery errors preserve committed
identity and status. Retry the same application_id and exact identity, including
optional email presence. A crash before delivery has no autonomous recovery.
If needed, resolve startup and replay AcceptTerms before retrying identity.
IdentitySubmitted uses application_id as the committed record reference and
version=1 with a deterministic Event ID (see architecture.md); no PII is included.
It shares the three-second caller-bound timeout and error classification above.

Terminal suppression uses the locked snapshot. A subsequent terminal transition
can race an already in-flight delivery; no network I/O is moved into a transaction
to prevent it. Stable facts and workflow guards must tolerate that stale message.

## Downstream classification

| Result | Retry/action |
|---|---|
| gRPC Unavailable, temporary network error | Bounded backoff |
| DeadlineExceeded | Retry only after considering whether the operation committed |
| ResourceExhausted / provider HTTP 429 | Backoff; honor provider retry hints |
| Transient provider HTTP 5xx | Bounded backoff |
| InvalidArgument | No blind retry; customer validation leaves the waiting stage unchanged |
| Unauthenticated / PermissionDenied; HTTP 401/403 | No blind retry; repair configuration and alert |
| NotFound | Reconcile ownership/existence; retry only if contract permits eventual consistency |
| AlreadyExists / FailedPrecondition; HTTP 409 | Distinguish exact replay from business conflict; do not suppress real conflicts |
| verified=false | REJECTED at IDENTITY_VERIFICATION; no technical retry |
| clear=false | PENDING_HUMAN_REVIEW; durable wait |
| Banker rejection | REJECTED at HUMAN_REVIEW; no technical retry |

VerifyIdentity itself still makes one provider call with caller context and no
retry loop. It does not persist results or reject applications. Its immutable
fixture provider has no network I/O. PR 14 caller Activities own retry behavior.
PR 15 ScreenSanctions likewise makes one provider call with caller context and
no retries or persistence. A sanctions match returns successful clear=false;
no match returns clear=true. Invalid input, cancellation, deadlines, provider
unavailability, and unexpected failures map to sanitized InvalidArgument,
Canceled, DeadlineExceeded, Unavailable, and Internal respectively. No technical
failure is represented by the clear boolean. PR 16 supplies caller Activity
retries and routes successful screening to APPROVED or PENDING_HUMAN_REVIEW
through separate conditional status persistence. No manual retry loop is added.
Sanitize errors and never place customer data or credentials in logs/alerts.

## Terminal persistence and recovery

PR 13 enforces restricted conditional transitions through domain rules and
Transactor.WithinTx with an application-row lock. An allowed edge whose current
target and rejection metadata match is a read-only replay, including matching
terminal rejection/failure. A delayed request after further progression returns
FailedPrecondition without overwriting newer state. The request has no durable
transition identity or ledger: this is outcome matching, not historical proof of
which request committed. Retry the same expected/new status and metadata after an
uncertain commit; do not change the payload to force acceptance. No automatic
retry or Temporal delivery is introduced by either internal API.

GetApplicationIdentity is a read-only lookup with no application retry loop or
current eligibility check. A missing identity returns NotFound. Human review cannot be
performed by generic status updates; it requires atomic audit/request-result persistence.
Technical
failure is permitted only from identity verification or sanctions screening;
callers must exhaust appropriate retries before classification. Uncertain review
persistence must be resolved by the same review_request_id and payload, not replaced with
another outcome.

Target terminal outcomes are APPROVED, REJECTED, and FAILED_TECHNICAL. Persist
completed_at equal to updated_at atomically with terminal lifecycle fields; exact replay
preserves timestamps. Normal Workflow closure follows confirmed persistence and completion
of all accepted Update handlers. Confirmed FAILED_TECHNICAL retains sanitized Workflow
failure. PR 17 remains the final core business implementation PR. PR 14 fails the workflow
for operational
reconciliation when bounded status persistence cannot be confirmed; it never
claims terminal persistence succeeded. Cancellation can race an in-flight RPC;
it does not prove a status write rolled back.
Reconciliation of abnormal closure must survive process restarts and cannot rely
on a request goroutine. Existing terminal records prevent recreation after
Temporal execution history retention expires.

No automatic FAILED_TECHNICAL-to-processing transition, reset, or closed-workflow
restart is part of this design. Any administrative correction needs a separate
reviewed process. Account creation, account-number generation, customer/user/account
management, notifications, and SendGrid are outside scope; their retries and deployment
are not target requirements.

## Human review durability (PR 17)

ReviewApplication has a ten-second cap covering lookups and Update completion,
shortened by the caller deadline. The SDK adapter waits for Completed, not merely
Accepted. Caller timeout/cancellation never proves rollback or cancels an accepted
review. Retry the identical review_request_id and payload; no manual retry loop runs.

Use application_id as Workflow ID and review_request_id as Update ID. Main BE
looks up the globally unique durable identity before delivery and verifies it
afterward. Exact replay works after closure. Changed payloads, request-ID reuse
across applications and competing decisions conflict. A cached Temporal result
alone does not prove matching payload or persistence.

RecordReviewActivity uses StartToClose=10s, ScheduleToClose=60s, InitialInterval=1s,
BackoffCoefficient=2, MaximumInterval=10s and MaximumAttempts=3. Reuse existing RPC
classification. Every retry uses the same complete command, including reason presence.
Reserve one decision before yielding. Exhaustion, nonretryable persistence failure
or inconsistent acknowledgment never releases it or changes the intended outcome.
The Update returns sanitized ReviewPersistenceUnresolved; after accepted handlers
finish, the Workflow fails with that type. Never overwrite uncertainty with
FAILED_TECHNICAL. A committed review can still be resolved by public exact replay;
missing durable results after abnormal closure require operational reconciliation.

Normal completion waits for confirmed persistence and AllHandlersFinished. External
cancellation/termination can interrupt handlers and requires reconciliation. There
is no automatic restart, background reconciliation, outbox or alternate decision.

Rollout is fresh executions only. Inventory and separately approve disposition of
PR 16 histories and legacy APPROVED rows before deployment. No history reset or
row backfill is included; see architecture.md and db.md.

## Optional later expiration

Expiration is outside core PR 17 and unimplemented. Previously proposed seven-day
terms/identity deadlines require separate approval, as does additive EXPIRED
contract/schema support. Any approved design must use durable timers and Main BE
deadline checks with persisted timestamps under the parent lock. Timely committed
actions win over delayed Signals; exact replay remains valid. Human review has no
automatic expiry. No expiration outcome is added to the core lifecycle here.

## Future verification

Use table-driven domain tests for transitions, time boundaries, and terminal guards.
Service unit tests use Mockery-generated consumer ports and Testify to verify
commit-before-delivery, no delivery on failed commit, replay, cancellation, and
error propagation. PostgreSQL integration tests cover atomic business persistence, rollback,
constraints, duplicate requests, review concurrency, and durable replay after closure.
Temporal SDK tests cover early/duplicate/reordered Signals, terminal approval closure,
concurrent Updates, handler completion, and retry-safe Activities. Live Temporal
integration tests cover actual message behavior, uncertain delivery, and worker
restarts in an approved disposable environment. Retain existing repository unit
tests until replacement/removal is explicitly approved.
