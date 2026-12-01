# Onboarding lifecycle

This is the approved PR 17 core target. PR 16.1 changes documentation only.
Status labels omit APPLICATION_STATUS_. PR 17 remains the final core business
implementation PR. Authentication and authorization remain outside scope.

## Current PR 16 boundary

Startup and post-commit terms/identity Signals are implemented. The worker consumes
terms then identity, verifies persisted identity, and separately persists pending
sanctions or identity rejection. It screens sanctions only after pending-sanctions
persistence is confirmed. A separate status Activity persists APPROVED for clear=true
or PENDING_HUMAN_REVIEW for clear=false. Both sanctions outcomes currently wait
durably; identity rejection completes after persistence. APPROVED is currently
nonterminal with NULL completed_at. Human review and expiration are unimplemented.
The generic status API still allows APPROVED to PENDING_ACCOUNT_CREATION; PR 17
must block this obsolete edge and implement terminal approval and review outcomes.

## Target flow

```mermaid
flowchart TD
    Start[StartApplication] --> Persist[Main BE commits pending terms]
    Persist --> Startup[Start Workflow with application_id]
    Startup --> Terms[Durably wait for terms Signal]
    Terms --> Identity[Main BE commits terms and status; sends Signal after commit]
    Identity --> WaitIdentity[Durably wait for identity Signal]
    WaitIdentity --> Validate[Main BE validates submitted identity]
    Validate -->|Invalid; no transition| WaitIdentity
    Validate -->|Commit identity and status; Signal after commit| Verify[Activity verifies identity]
    Verify -->|Mismatch| RejectIdentity[Persist REJECTED at IDENTITY_VERIFICATION and completed_at]
    Verify -->|Verified| Pending[Persist PENDING_SANCTIONS_SCREENING]
    Pending --> Screen[Activity screens sanctions]
    Screen -->|Clear| Approve[Persist terminal APPROVED and completed_at]
    Screen -->|Match| ReviewPending[Persist PENDING_HUMAN_REVIEW]
    ReviewPending --> Review[Durably wait for human review Update]
    Review -->|Approve| ReviewApprove[Atomically persist audit, request result, APPROVED and completed_at]
    Review -->|Reject| ReviewReject[Atomically persist audit, request result, REJECTED at HUMAN_REVIEW and completed_at]
    ReviewApprove --> Handlers[Complete accepted Update handlers with durable results]
    ReviewReject --> Handlers
    Handlers --> End[Close Workflow after confirmed persistence]
    Approve --> End
    RejectIdentity --> End
    Technical[Eligible exhausted verification or screening failure] --> Failed[Persist FAILED_TECHNICAL and completed_at]
    Failed --> FailEnd[End Workflow with sanitized failure after persistence]
```

Every persistence arrow requires confirmation before the next step. Invalid
customer input leaves the action available for correction. Identity mismatch and
human rejection are business outcomes; a sanctions match requires review. Retry
technical failures within bounded Activity budgets before terminal classification.
Unresolved persistence fails for reconciliation without claiming an outcome or
switching targets. Cancellation never proves rollback.

```mermaid
stateDiagram-v2
    [*] --> PENDING_TERMS_ACCEPTANCE
    PENDING_TERMS_ACCEPTANCE --> PENDING_IDENTITY_SUBMISSION: Terms committed
    PENDING_IDENTITY_SUBMISSION --> PENDING_IDENTITY_VERIFICATION: Identity committed
    PENDING_IDENTITY_VERIFICATION --> REJECTED: Identity mismatch persisted
    PENDING_IDENTITY_VERIFICATION --> PENDING_SANCTIONS_SCREENING: Verification success persisted
    PENDING_IDENTITY_VERIFICATION --> FAILED_TECHNICAL: Eligible exhausted failure persisted
    PENDING_SANCTIONS_SCREENING --> APPROVED: Clearance persisted
    PENDING_SANCTIONS_SCREENING --> PENDING_HUMAN_REVIEW: Match persisted
    PENDING_SANCTIONS_SCREENING --> FAILED_TECHNICAL: Eligible exhausted failure persisted
    PENDING_HUMAN_REVIEW --> APPROVED: Approval and audit committed
    PENDING_HUMAN_REVIEW --> REJECTED: Rejection and audit committed
    APPROVED --> [*]
    REJECTED --> [*]
    FAILED_TECHNICAL --> [*]
```

APPROVED, REJECTED, and FAILED_TECHNICAL are terminal business outcomes, with no
normal outgoing transition. Persist completed_at equal to updated_at atomically
with terminal status and rejection metadata. Identity rejection uses
IDENTITY_VERIFICATION; human rejection uses HUMAN_REVIEW. Other outcomes have no
rejection step. Exact replay preserves timestamps. Accepted review Updates return
confirmation only after audit, request result, and transition commit; all accepted
handlers finish before closure. Durable exact replay must work after closure.

Account Service, account creation/number generation, customer/user/account
management, notifications, and SendGrid are outside scope. Retain all protobuf
numbers and database enum values: COMPLETED (8), PENDING_WORKFLOW_START (9), and
PENDING_ACCOUNT_CREATION (10) are legacy statuses, never new transition targets.
Existing rows/histories are not migrated here. PR 17 must define compatibility and
reconciliation for current APPROVED rows and running PR 16 Workflows before rollout.

## Delivery and recovery

StartApplication persists pending terms before Temporal startup and never advances
business status. Retry failed/uncertain startup with the same request_id. A crash
in the commit-to-start gap has no autonomous recovery. AcceptTerms and SubmitIdentity
commit their data/status before direct Signals. Exact nonterminal replay redelivers
without business writes; terminal replay skips Temporal. PR 17 must extend terminal
suppression to APPROVED. Retry the exact action after resolving startup and missing
terms delivery if needed. No outbox, dispatcher, or automatic restart is introduced.

Normal closure follows terminal persistence. Abnormal closure requires operational
reconciliation, not inference of a business outcome. Preserve existing bounded
Activity retries and FAILED_TECHNICAL behavior; see retry-policy.md.

## Optional later expiration

Expiration is outside core PR 17 and is not implemented. EXPIRED requires separate
additive contract/schema approval. Previously proposed seven-day terms and identity
deadlines are optional later work. Any approved design must use durable timers and
Main BE deadline checks against persisted timestamps under the parent lock. Delayed
startup/Signals must not reset deadlines or expire timely committed actions; exact
committed replay remains valid. Human review has no automatic expiry.
