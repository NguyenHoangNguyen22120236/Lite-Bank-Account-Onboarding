# Database Tables

PostgreSQL schema for this study project. The three migrated application-owned tables share one database and use foreign keys. PR 17 adds durable review persistence; its exact schema remains to be approved. Account, user, customer, and banker management tables are outside scope.

Columns are NOT NULL unless marked nullable. This document records requirements and proposed adjustments; it is not a migration or authorization to alter the database.

## Approved architecture after PR 09

PR 09 corrects the PR 08 target to direct SDK communication; the schema is unchanged.
The target starts Temporal after StartApplication persistence and sends Signals
after terms/identity commits. Business status is separate from startup/Signal
delivery state. Both clearance paths end at terminal APPROVED in the PR 17 target. FAILED_TECHNICAL is
terminal. Expiration is optional later work outside core PR 17; EXPIRED needs separate additive protobuf/PostgreSQL enum approval.
See onboarding-flow.md for transitions and architecture.md for ownership.

## PR 01 migration coverage

`migrations/00001_application_foundation.sql` implements only `applications`, `terms_acceptances`, and `application_identities`, owned by Application Service. Review persistence remains PR 17 work. No account/user/customer/banker tables or cross-service foreign keys are required. Shared placement never authorizes cross-service table access.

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
| completed_at | timestamptz | PR 13 sets it equal to updated_at for generic REJECTED and FAILED_TECHNICAL transitions. Current APPROVED remains NULL. PR 17 must atomically set it equal to updated_at for terminal APPROVED, REJECTED, and FAILED_TECHNICAL; nonterminal targets remain NULL and exact replay preserves timestamps. |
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

## Review persistence (PR 17 target)

There is no migrated review table or request-result ledger today. ReviewApplication
is unimplemented. PR 17 remains the final core business implementation PR.

The planned review audit records application reference, final decision, optional
reason, and reviewed_at. At most one final review wins per application. Final
HumanReviewDecision values are APPROVED/REJECTED; PENDING is not a final decision.
Authentication and authorization are outside scope. No user/banker table, reviewer
foreign key, or authenticated reviewer propagation is required; reviewer_id is not
in the public protobuf request. Any additional audit identity contract requires
explicit design rather than an invented API field.

Persist review_request_id, the original request payload (including optional reason
presence), and the original response/result durably. Same ID and exact payload
returns the original result; changed payload conflicts. Application uniqueness alone
cannot enforce request replay. Decide the exact tables, uniqueness scopes, and
aggregate boundary during PR 17 design. Use parent-row locking and constraints so
concurrent competing decisions cannot both win or overwrite an accepted decision.

A service-owned Transactor.WithinTx must atomically persist review audit, request
result, status, updated_at, completed_at, and rejected_at_step. Approval ends at
APPROVED without a rejection step; rejection ends at REJECTED with HUMAN_REVIEW.
completed_at equals updated_at on the transition. Exact replay performs no business
writes or timestamp changes. The accepted Update returns confirmation only after
commit. Finish accepted Update handlers before Workflow closure. Durable request
lookup must support exact replay after closure without relying on Temporal history.
No migration is introduced or authorized by this documentation-only PR.

## Relationships

| Parent key | Foreign key | Cardinality |
|---|---|---|
| applications.application_id | application_identities.application_id | One to zero or one. |
| applications.application_id | terms_acceptances.application_id | One to many; unique per application and term. |
| applications.application_id | Planned review application reference | One to zero or one final review; exact schema awaits approval. |

PR 01 foreign keys use ON UPDATE NO ACTION and ON DELETE NO ACTION. No cascading
deletion policy is assumed for planned review persistence.

## Remaining decisions and contract differences

- Retain all existing protobuf enum numbers and PostgreSQL enum values. COMPLETED
  (8), PENDING_WORKFLOW_START (9), and PENDING_ACCOUNT_CREATION (10) are legacy
  compatibility statuses and must not be targets for new transitions.
- Target terminal outcomes are APPROVED, REJECTED, and FAILED_TECHNICAL. Current
  Terminal() excludes APPROVED and includes legacy COMPLETED. The current generic
  status API permits APPROVED to PENDING_ACCOUNT_CREATION and leaves approval's
  completed_at NULL. PR 17 must align domain guards, timestamps, replay suppression,
  startup reconciliation, and tests while preserving legacy record compatibility.
- Existing APPROVED rows with NULL completed_at and running PR 16 histories need
  an explicit rollout/reconciliation decision before PR 17. No backfill or migration
  occurs here. PR 16's fresh-execution policy does not prove PR 17 replay compatibility.
- StartApplication request_id has durable replay handling. Review request/result
  storage and internal persistence/read contracts remain PR 17 design work.
- Protobuf does not expose completed_at. GetApplication remains unimplemented;
  its retained optional account_number field is outside target behavior and must
  not require account creation or lookup. Do not change contracts in PR 16.1.
- Generic status updates match only the current target and rejection metadata;
  they have no historical transition ledger. Human review needs dedicated atomic
  persistence rather than a generic status write.

## Current PR 16 implementation boundary

| Area | Current implementation | PR 17 target or remaining limitation |
|---|---|---|
| Start | Create/GetByRequestID then direct WorkflowStarter after commit | Same-request manual retry; align terminal approval reconciliation |
| Terms/identity | Transactional data/status; direct post-commit Signals; exact nonterminal replay redelivers | Include APPROVED in terminal delivery suppression |
| Worker | Gates, verification and screening; separate conditional status Activities; waits at APPROVED/PENDING_HUMAN_REVIEW | Close after terminal approval persistence; durable review Updates |
| Technical failure | Terminal with completed_at from verification/screening only | Preserve bounded retries, reconciliation, and no ordinary resume |
| Reviews | No migrated audit/request store; RPC unimplemented | Atomic audit/request/result/terminal transition, concurrency protection, durable exact replay |
| Reads | GetApplicationIdentity reuses aggregate query through pool or transaction; GetApplication unimplemented | Review replay lookup contract still requires design |
| Delivery | No outbox, delivery table, dispatcher, or autonomous recovery | Manual startup/exact Signal retries; missing/closed targets require reconciliation |
| Existing executions | PR 16 fresh executions only; no GetVersion or migration | Define PR 17 history/legacy-data rollout before deployment |

Workflow ID equals application_id. Retained executions use USE_EXISTING and
REJECT_DUPLICATE; IDs alone do not deduplicate after history retention. Terminal
database state blocks ordinary terminal replay; nonterminal history loss requires
operational reconciliation. Startup never writes business status or timestamps.
Linked original Human diagrams are historical sources, not current requirements.
