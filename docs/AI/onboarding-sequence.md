# Onboarding sequences

Diagrams describe the approved PR 17 target unless labeled otherwise. PR 16.1 is
documentation only. PR 17 remains the final core business implementation PR.
Current PR 16 implements startup, terms/identity Signals, verification, screening,
and separate conditional status Activities. Identity rejection completes after
persistence; APPROVED and PENDING_HUMAN_REVIEW both wait durably. APPROVED currently
has NULL completed_at. Human review Updates and terminal approval closure are PR 17
work. Expiration is optional later work; no timer is part of these core sequences.

## Creation and customer actions

```mermaid
sequenceDiagram
    autonumber
    actor Customer
    participant Main as Main BE
    participant DB as PostgreSQL
    participant T as Temporal
    participant W as Workflow
    Customer->>Main: StartApplication(request_id)
    Main->>DB: Insert application pending terms (autocommit)
    DB-->>Main: Commit
    Main->>T: Ensure started (Workflow ID = application_id)
    T-->>Main: Accepted or existing
    Main->>DB: Read current persisted application
    DB-->>Main: Current business status
    Main-->>Customer: Application ID and persisted status
    T->>W: Execute Workflow task
    Note over W: Register handlers; durable wait for terms
    Customer->>Main: AcceptTerms(application_id, term_id)
    Main->>DB: WithinTx: lock, domain decision, acceptance, status
    DB-->>Main: Commit
    Main->>T: TermsAccepted(stable event ID, committed reference)
    T-->>Main: Delivery accepted
    Main-->>Customer: accepted = true
    T->>W: Deliver Signal
    Note over W: Durable wait for identity
    Customer->>Main: SubmitIdentity(application_id, identity)
    Main->>DB: WithinTx: lock, validate, identity, pending verification
    DB-->>Main: Commit
    Main->>T: IdentitySubmitted(stable event ID, committed reference)
    T-->>Main: Delivery accepted
    Main-->>Customer: Application ID and persisted status
    T->>W: Deliver Signal
    Note over W: Process only after both committed actions are established
```

This sequence is already implemented, except review handler registration is PR 17.
Startup never changes business status. Exact nonterminal action replay repeats
Signal delivery without business writes; terminal replay skips it. PR 17 must
include APPROVED in terminal suppression. Temporal acceptance is not processing.
Errors after commit preserve data and require exact retry or reconciliation. No
Temporal/provider call runs inside a database transaction; there is no delivery
store or automatic recovery. Early/reordered Signals are buffered; duplicates
cannot repeat completed gates. See architecture.md for the fixed v1 event encoding.

## Automated processing

```mermaid
sequenceDiagram
    participant W as Workflow
    participant A as Activities
    participant Main as Main BE
    participant Third as Third-party Service
    W->>A: VerifyIdentityActivity(application_id)
    A->>Main: GetApplicationIdentity(application_id)
    Main-->>A: Persisted IdentityInfo
    A->>Third: VerifyIdentity(identity retained inside Activity)
    Third-->>A: verified
    A-->>W: verified only
    alt Identity mismatch
        W->>A: Persist REJECTED at IDENTITY_VERIFICATION
        A->>Main: Conditional status write including completed_at
        Main-->>A: Persisted
        A-->>W: Persistence confirmed
        Note over W: Close successfully
    else Verified
        W->>A: Persist PENDING_SANCTIONS_SCREENING
        A->>Main: Conditional transition
        Main-->>A: Persisted
        A-->>W: Persistence confirmed
        W->>A: ScreenSanctionsActivity(application_id)
        A->>Main: GetApplicationIdentity(application_id)
        Main-->>A: Persisted IdentityInfo
        A->>Third: ScreenSanctions(identity retained inside Activity)
        Third-->>A: clear
        A-->>W: clear only
        alt Clear
            W->>A: Persist terminal APPROVED
            A->>Main: Conditional approval including completed_at
            Main-->>A: Persisted
            A-->>W: Persistence confirmed
            Note over W: PR 17 closes; current PR 16 waits with NULL completed_at
        else Match
            W->>A: Persist PENDING_HUMAN_REVIEW
            A->>Main: Conditional transition
            Main-->>A: Persisted
            A-->>W: Persistence confirmed
            Note over W: Durable wait for human review
        end
    end
```

Main BE owns domain decisions and service-owned transactions with parent-row locks.
Workers never write application tables. Identity remains within Activities and
service calls, outside Workflow history/logs. Status retries keep identical commands
and never repeat completed verification/screening. Eligible exhausted processing
failures may persist FAILED_TECHNICAL with completed_at before sanitized Workflow
failure. Unresolved status persistence fails for reconciliation without claiming a
committed outcome or replacing the intended target. Cancellation is not rollback.

## Human review Update (PR 17 target)

```mermaid
sequenceDiagram
    actor Reviewer
    participant Main as Main BE
    participant T as Temporal
    participant W as Workflow
    participant A as Review persistence Activity
    participant DB as PostgreSQL
    Reviewer->>Main: ReviewApplication(review_request_id, decision, reason)
    Main->>Main: Validate request; resolve durable replay when present
    Main->>T: Update with stable review_request_id (new request)
    T->>W: Execute Update handler
    W->>W: Check phase; reserve one decision before yielding
    W->>A: Persist accepted review
    A->>Main: Record review and request identity
    Main->>DB: WithinTx: lock, domain decision, audit, request result, terminal lifecycle fields
    DB-->>Main: Commit
    Main-->>A: Durable result
    A-->>W: Persistence confirmed
    W-->>T: Update completed with durable decision result
    T-->>Main: Accepted decision and persisted terminal status
    Main-->>Reviewer: ReviewApplicationResponse
    Note over W: Await all accepted Update handlers finishing, then close
```

Authentication and authorization remain outside scope; reviewer_id is not a public
request field. No user/banker tables or authenticated context are prerequisites.
Only APPROVED/REJECTED are final choices. Human rejection stores HUMAN_REVIEW.
Audit, request result, status, completed_at, and rejection metadata commit atomically.
Competing decisions cannot both win. Pure Update validation performs no I/O; reserve
the decision before yielding. Main BE locking/domain rules/constraints enforce
persistence safety. decision_accepted confirms durable persistence, not mere Update
acceptance. A timeout after acceptance is uncertain: retry the same ID/payload.

Exact replay returns the original durable result, including after Workflow closure;
changed payload under the same ID conflicts. Main BE must resolve durable replay
without requiring a live Update handler. The precise persistence/read contracts
remain PR 17 design work. Temporal deduplication alone cannot satisfy durable replay.
All accepted handlers must finish before closure, including concurrent handlers.

## Startup retry (implemented)

```mermaid
sequenceDiagram
    actor Customer
    participant Main as Main BE
    participant DB as PostgreSQL
    participant T as Temporal
    Customer->>Main: StartApplication(request_id)
    Main->>DB: Insert application pending terms
    DB-->>Main: Committed
    Note over Main,T: Crash before start or acknowledgment lost
    Main-->>Customer: Error or no response; commit may have succeeded
    Customer->>Main: Retry same request_id
    Main->>DB: Duplicate insert; read existing application
    DB-->>Main: Same application_id and current status
    alt Application terminal
        Main-->>Customer: Persisted result; no Temporal call
    else Application nonterminal
        Main->>T: EnsureStarted with same application_id
        T-->>Main: Started, running, or closed outcome
        Main->>DB: Read current persisted application
        Main-->>Customer: Current status or reconciliation error
    end
```

Without retry, the commit-to-start gap can remain indefinitely. Retained closed
executions are not recreated; nonterminal history loss needs reconciliation.
PR 17 must align terminal detection and successful-closure reconciliation with
APPROVED; current code recognizes COMPLETED/REJECTED for successful closure.
Legacy enum values remain unchanged, with no new legacy transitions. Existing
PR 16 histories and APPROVED rows need an explicit compatibility/reconciliation
plan before PR 17 deployment; no automatic migration, reset, or restart is supplied.
