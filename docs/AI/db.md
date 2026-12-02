# Database Tables

Four application-owned tables share one database with foreign keys. Migration 00002 adds the approved durable review table. Account, user, customer, and banker management tables are outside scope.

Columns are NOT NULL unless marked nullable. This document records requirements and proposed adjustments; it is not a migration or authorization to alter the database.

## Approved architecture after PR 09

PR 09 corrects the PR 08 target to direct SDK communication; the schema is unchanged.
The target starts Temporal after StartApplication persistence and sends Signals
after terms/identity commits. Business status is separate from startup/Signal
delivery state. Both clearance paths end at terminal APPROVED in the PR 17 target. FAILED_TECHNICAL is
terminal. Expiration is optional later work outside core PR 17; EXPIRED needs separate additive protobuf/PostgreSQL enum approval.
See onboarding-flow.md for transitions and architecture.md for ownership.

## PR 01 migration coverage

`migrations/00001_application_foundation.sql` implements `applications`, `terms_acceptances`, and `application_identities`; migration 00002 adds `application_reviews`. All are owned by Application Service. No account/user/customer/banker tables or cross-service foreign keys are required. Shared placement never authorizes cross-service table access.

Goose manages the transactional Up and Down migration. Application code supplies UUIDs and timestamps; there are no defaults, triggers, or extensions. Business validation and state transitions remain outside SQL. Down deletes the application data and is only intended for disposable development/test databases.

## applications

| Column | Type | Constraints / meaning |
|---|---|---|
| application_id | uuid | Parent PK; referenced by child tables. No outgoing FK; the export's unexplained FK label is not implemented. |
| request_id | uuid | NOT NULL UNIQUE; client-generated StartApplicationRequest.request_id. StartApplication resolves duplicate inserts by reading the existing application without overwriting it. |
| status | enum | Follows ApplicationStatus in application.proto. |
| temporal_workflow_id | varchar | Unique; assigned at application creation as the string form of application_id and reused for Temporal start retries. |
| created_at | timestamptz | Creation time. |
| updated_at | timestamptz | Last update time. |
| completed_at | timestamptz | Nullable. New APPROVED, REJECTED and FAILED_TECHNICAL transitions set it equal to updated_at atomically. Nonterminal targets keep it NULL; exact replay preserves timestamps. Legacy rows are not backfilled. |
| rejected_at_step | enum | Nullable; follows RejectedAtStep in application.proto. |

ApplicationStatus values (APPLICATION_STATUS_ prefix): UNSPECIFIED, PENDING_TERMS_ACCEPTANCE, PENDING_IDENTITY_SUBMISSION, PENDING_IDENTITY_VERIFICATION, PENDING_SANCTIONS_SCREENING, PENDING_HUMAN_REVIEW, APPROVED, REJECTED, COMPLETED, PENDING_WORKFLOW_START, PENDING_ACCOUNT_CREATION, FAILED_TECHNICAL.

RejectedAtStep values (REJECTED_AT_STEP_ prefix): UNSPECIFIED, IDENTITY_VERIFICATION, HUMAN_REVIEW. PR 01 uses named PostgreSQL enums `application_status` and `rejected_at_step`, storing the full protobuf names and excluding UNSPECIFIED. An absent rejection step is SQL NULL.

## terms_acceptances

| Column | Type | Constraints / meaning |
|---|---|---|
| acceptance_id | uuid | PK. |
| application_id | uuid | FK to applications.application_id. |
| term_id | varchar | Identifier supplied by frontend; backend stores the request value. No backend terms-definition table. |
| accepted_at | timestamptz | Acceptance time. |

Confirmed unique constraint: (application_id, term_id). This allows multiple distinct terms per application and prevents duplicates for the same terms. The relationship is consequently one-to-many, adjusting the exported one-to-one label.

PR 04 restricts the AcceptTerms onboarding API to one distinct term per application,
while retaining this broader schema capability. It locks the application row in a
transaction before checking existing acceptances and the state transition. The
acceptance insert and status/timestamp update commit together. Same-term retries
after progression are read-only successes; different terms conflict. An acceptance
already present while status is pending terms is inconsistent and is not repaired
by this API. Other writers must follow the same parent-lock protocol when adding
terms; the per-term unique constraint alone does not enforce the API restriction.

## application_identities

| Column | Type | Constraints / meaning |
|---|---|---|
| application_id | uuid | PK and FK to applications.application_id. |
| id_number | varchar | Submitted identity number; not globally unique across applications. |
| full_name | varchar | Applicant name. |
| date_of_birth | date | Birth date. |
| id_expiry_date | date | Document expiry date. |
| phone_number | varchar(20) | Submitted phone. |
| email | varchar | Nullable. |
| created_at | timestamptz | Creation time. |

At most one identity record per application; repeat applications by a customer are allowed.

SubmitIdentity locks the parent application before reading identity or deciding
a transition. The first valid submission inserts identity and advances
PENDING_IDENTITY_SUBMISSION directly to PENDING_IDENTITY_VERIFICATION in one
service-owned transaction. Both writes use the same UTC timestamp. PR 11 sends
IdentitySubmitted after commit, including exact nonterminal replay. Terminal
replay skips delivery. Failure preserves committed data/status. Pending verification
means identity is ready, not that processing has begun. SubmitIdentity never starts Temporal.

Exact stored identity replay is read-only and returns current persisted status,
including legacy PENDING_WORKFLOW_START. Equality includes optional email presence.
Changed submissions conflict. Missing identity after progression and identity at a
pre-submission status are invalid and are not repaired. Current age/expiry checks
apply only to first submission. Every writer follows the parent-lock protocol.

## Direct startup consistency and future expiration

StartApplication inserts one PENDING_TERMS_ACCEPTANCE application before calling
WorkflowStarter through the Temporal SDK adapter. Its single insert commits
atomically without an explicit multi-operation transaction. request_id uniqueness
serializes concurrent inserts; duplicate requests read the same application.
temporal_workflow_id remains application_id. Startup refreshes persisted state,
never writes business progress, and skips terminal applications.

There are no startup-intent or Signal-intent rows, delivery tables, Transactional
Outbox, or dispatcher. PostgreSQL and Temporal are not one transaction. On failed
or uncertain startup, retry StartApplication with the same request_id. A crash
after commit can leave the application without a workflow until retry. No automatic
recovery is guaranteed. Retained closed executions cannot be reused; nonterminal
records whose history has been forgotten require operational reconciliation.
No schema change or migration is introduced.

AcceptTerms and SubmitIdentity retain service-owned Transactor.WithinTx and
aggregate repository ownership. Implemented Signals go directly to Temporal after
commit; their retry/response semantics must address possible lost delivery.

Legacy PENDING_WORKFLOW_START values and existing executions are not rewritten.
The old ResolveWorkflowStart repository method remains unused by the services for
compatibility with existing tests; it does not define the new startup behavior.

Expiration is optional later work outside core PR 17. Any separately approved
implementation must use persisted timestamps, durable timers, and Main BE deadline
checks under the parent lock. Previously proposed seven-day deadlines are not
implemented. Timely committed actions win over late Signals; exact replay remains
valid. EXPIRED requires additive contract/schema approval.

## Review persistence (PR 17)

Migration 00002_application_reviews.sql adds one application-owned table. The
Application aggregate repository owns its SQL; the Worker accesses it only through
RecordApplicationReview. Migration application requires explicit environment approval.

| Column | Definition |
|---|---|
| application_id | UUID primary key and FK to applications; NO ACTION |
| review_request_id | UUID NOT NULL UNIQUE globally |
| decision | Text, final APPROVED/REJECTED decision names only |
| reason | Nullable text; NULL differs from present-empty |
| reviewed_at | Timestamptz NOT NULL, supplied by Main BE |
| result_status | Existing application_status enum, matching decision |
| decision_accepted | Boolean NOT NULL, constrained true |

The decision/result check restricts approved reviews to APPROVED and rejected
reviews to REJECTED. The application key plus result fields reconstructs the
complete original response; no separate ledger or JSON result blob is needed.
There are no reviewer/user tables, defaults, triggers, or extensions.

RecordApplicationReviewService owns WithinTx: lock the parent, resolve durable
identity, validate the domain transition, insert review, and conditionally update
the application. Related writes commit or roll back together. Parent locks serialize
competing writers; global request uniqueness also protects different applications.
Exact replay checks stored payload before current-state eligibility and performs
no business writes. IDs compare as UUIDs; reason equality includes presence and
exact contents. Reasons must be valid UTF-8 and NUL-free, without trimming.

Approval stores APPROVED without rejection metadata. Rejection stores REJECTED at
HUMAN_REVIEW. reviewed_at, updated_at and completed_at share one UTC timestamp at
microsecond precision. Confirmation follows commit. An uncertain commit is retried
with the identical request, never a different outcome. No data backfill is included.

## Relationships

| Parent key | Foreign key | Cardinality |
|---|---|---|
| applications.application_id | application_identities.application_id | One to zero or one. |
| applications.application_id | terms_acceptances.application_id | One to many; unique per application and term. |
| applications.application_id | application_reviews.application_id | One to zero or one final review. |

PR 01 foreign keys use ON UPDATE NO ACTION and ON DELETE NO ACTION. No cascading
deletion is also disabled for review persistence.

## Compatibility and deployment

Terminal states are APPROVED, REJECTED, FAILED_TECHNICAL and legacy COMPLETED.
Retain every enum value and number; legacy startup/account/completed statuses are
not new transition targets. Generic status updates cannot persist review outcomes.
GetApplication remains unimplemented; no account creation or account lookup is required.

Deploy only for fresh executions after inventory and approved disposition of all
PR 16 histories. Existing APPROVED rows with NULL completed_at are not repaired by
this migration or by request replay. Any repair needs separate approval. Deploy
the additive migration and Main BE before the new Worker. See architecture.md.

## Current implementation boundary

Start uses durable request identity and direct post-commit SDK startup. Terms and
identity use parent-lock transactions followed by Signals. Terminal replay includes
APPROVED and suppresses delivery. Worker processing persists each outcome through
separate Activities. Sanctions clearance completes normally; matches wait for review.
Human review uses Updates and atomic audit/request/result/lifecycle persistence.
Public exact replay works without a live Workflow. Technical-failure behavior is
unchanged. No outbox, delivery store, background recovery, account creation,
notifications, authentication, or expiration is introduced.
