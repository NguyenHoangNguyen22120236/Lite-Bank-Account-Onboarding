# Onboarding lifecycle

This is the future orchestration target, corrected in PR 09 to direct SDK calls.
PR 09 implements startup; PR 10 adds post-commit TermsAccepted; PR 11 adds
IdentitySubmitted. Both waits are durable. PR 14 verifies identity and persists
pending sanctions or identity rejection in separate Activities. PR 16 screens
sanctions after pending sanctions is confirmed, then separately persists APPROVED
or PENDING_HUMAN_REVIEW and waits durably. Rejection completes only after
persistence. Updates, account/notification Activities,
and timers remain staged. Status labels omit
APPLICATION_STATUS_. EXPIRED requires a future additive contract/schema change.

PR 13 implements internal status persistence and identity lookup used by PR 14.
The generic status API permits only verification to screening/rejection/technical
failure, screening to approval/human review/technical failure, and approval to
pending account creation. Rejection must name IDENTITY_VERIFICATION. Customer-action
transitions, human review outcomes, completion, and legacy startup transitions
remain owned by their dedicated use cases. Technical failure after approval or
during review/account creation is blocked pending the required reconciliation design.
Exact current-target replay preserves timestamps; stale requests fail without writes.
The diagrams below continue to show the complete future lifecycle.

```mermaid
flowchart TD
    Start[Customer starts application] --> Persist[Main BE commits application pending terms]
    Persist --> Startup[Start workflow with application_id]
    Startup --> Terms[Durably wait for terms or deadline]
    Terms --> Accept[Main BE commits acceptance and status; then sends a direct Signal]
    Accept --> Identity[Durably wait for identity or deadline]
    Identity --> Validate[Main BE validates submitted identity]
    Validate -->|Invalid; no state transition| Identity
    Validate -->|Commit identity and status; then send a direct Signal| Verify[Activity verifies identity]
    Verify -->|Not verified| Reject[Main BE records REJECTED]
    Verify -->|Verified| Screen[Activity screens sanctions]
    Screen -->|Clear| Approve[Main BE records APPROVED]
    Screen -->|Match| Review[Durably wait for human review Update]
    Review -->|Approve and persist audit| Approve
    Review -->|Reject and persist audit| Reject
    Approve --> Account[Record pending account creation; create account idempotently]
    Account --> Complete[Main BE records COMPLETED]
    Terms -->|Deadline; Main BE confirms action absent| Expire[Main BE records EXPIRED]
    Identity -->|Deadline; Main BE confirms action absent| Expire
    Complete --> Notify[Notification Activity]
    Reject --> Notify
    Notify --> End[Close after required persistence]
    Expire --> End
    Technical[Unrecoverable technical failure after reconciliation] --> Failed[Main BE records FAILED_TECHNICAL]
    Failed --> End
```

Invalid customer input leaves the action available for correction. Identity
mismatch and banker rejection are business outcomes. Technical retries happen
before terminal failure. Notification failure never reverses completion/rejection.

```mermaid
stateDiagram-v2
    [*] --> PENDING_TERMS_ACCEPTANCE
    PENDING_TERMS_ACCEPTANCE --> PENDING_IDENTITY_SUBMISSION: Terms committed
    PENDING_IDENTITY_SUBMISSION --> PENDING_IDENTITY_VERIFICATION: Identity committed
    PENDING_IDENTITY_VERIFICATION --> REJECTED: Identity mismatch
    PENDING_IDENTITY_VERIFICATION --> PENDING_SANCTIONS_SCREENING: Verified
    PENDING_SANCTIONS_SCREENING --> APPROVED: Clear
    PENDING_SANCTIONS_SCREENING --> PENDING_HUMAN_REVIEW: Match
    PENDING_HUMAN_REVIEW --> APPROVED: Approval persisted
    PENDING_HUMAN_REVIEW --> REJECTED: Rejection persisted
    APPROVED --> PENDING_ACCOUNT_CREATION
    PENDING_ACCOUNT_CREATION --> COMPLETED: Account established
    PENDING_TERMS_ACCEPTANCE --> EXPIRED: Terms deadline
    PENDING_IDENTITY_SUBMISSION --> EXPIRED: Identity deadline
    COMPLETED --> [*]
    REJECTED --> [*]
    EXPIRED --> [*]
    FAILED_TECHNICAL --> [*]
```

FAILED_TECHNICAL is reachable from nonterminal processing after unrecoverable
technical failure and external-effect reconciliation; repeated arrows are omitted.
Terminal states have no normal outgoing transition. An existing account must be
reconciled to completion, not failed because its response was lost.

Terms expire seven days after creation; identity expires seven days after persisted
acceptance. Main BE checks deadlines during action transactions with explicit time
passed to domain rules. New actions at or after the deadline fail; exact replay of
committed actions remains valid. Expiration locks and rechecks persisted actions,
so delayed Signals cannot expire an action committed on time. Human review does
not automatically expire or reject; overdue review requires operational alerts.

PENDING_WORKFLOW_START is retained for legacy compatibility, not used for new
target applications. Startup delivery is separate from business progress.
APPROVED is not COMPLETED; notification delivery is separate from both.
Normal workflow closure follows terminal persistence. Abnormal closure requires
reconciliation rather than inference of a business outcome.

PR 09 starts Temporal after persistence without changing business status. Failed
or uncertain startup requires StartApplication retry with the same request_id.
A crash in this gap has no autonomous recovery. SubmitIdentity commits pending
verification then sends IdentitySubmitted in PR 11. The workflow consumes terms,
then identity, executes identity verification and sanctions processing, and waits
after confirmed APPROVED or PENDING_HUMAN_REVIEW persistence. Exact
nonterminal replay of either action redelivers without business writes; terminal
replay skips Temporal. Delivery errors do not undo committed data/status; retry
the exact action after resolving startup and missing terms delivery if needed.
