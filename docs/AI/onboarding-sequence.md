# Onboarding sequences

Future orchestration target corrected in PR 09 to direct SDK communication.
Startup is implemented in PR 09; PR 10 adds TermsAccepted delivery and consumption.
PR 11 adds IdentitySubmitted delivery and consumption. Updates, later Activities, and
expiry remain staged. These internal messages are not new protobuf declarations.
PR 14 consumes terms then identity, verifies identity, and persists the result.
PR 16 screens sanctions after confirmed pending-sanctions persistence, separately
persists APPROVED or PENDING_HUMAN_REVIEW, and waits durably. Identity rejection
completes successfully after persistence. Notification remains future work.
Diagrams show the full target; deadlines and later processing are future work.
See architecture.md and retry-policy.md for ownership and recovery.

PR 13 supplies GetApplicationIdentity and restricted UpdateApplicationStatus RPCs;
PR 14 calls both from Activities. Identity lookup is one ApplicationRepository read,
using the pool unless a transaction context is supplied. Status writes validate
the requested edge, then use WithinTx, GetByIDForUpdate, a domain decision, and a
conditional lifecycle-field UPDATE. Matching current-target replay commits a
read-only transaction; stale/conflicting requests fail without overwriting state.
Human review persistence and account completion below remain future dedicated APIs.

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
    T->>W: Execute workflow task
    Note over W: Register handlers; durable wait for terms/deadline
    Customer->>Main: AcceptTerms(application_id, term_id)
    Main->>DB: WithinTx: lock, domain decision, acceptance, status
    DB-->>Main: Commit
    Main->>T: TermsAccepted(stable event ID, committed reference)
    Main-->>Customer: accepted = true
    T->>W: Deliver Signal
    Note over W: Durable wait for identity/deadline
    Customer->>Main: SubmitIdentity(application_id, identity)
    Main->>DB: WithinTx: lock, validate, identity, pending verification
    DB-->>Main: Commit
    Main->>T: IdentitySubmitted(stable event ID, committed reference)
    Main-->>Customer: Application ID and persisted status
    T->>W: Deliver Signal
    Note over W: Process only after both committed actions are established
```

StartApplication succeeds after Temporal accepts or confirms an existing running
execution and Main BE refreshes persisted state. Startup never changes business
status. Terms Signal delivery is implemented in PR 10; identity delivery in PR 11.
Exact nonterminal AcceptTerms or SubmitIdentity replay repeats delivery without business writes;
terminal replay skips it. Delivery errors preserve the commit and require retry
or reconciliation as defined in retry-policy.md. accepted=true confirms delivery
acceptance for nonterminal calls, not workflow processing.
There is no durable delivery intent or automatic recovery process. Temporal
acceptance is not workflow processing. External calls remain outside transactions.

## Automated processing

```mermaid
sequenceDiagram
    participant W as Workflow
    participant A as Activities
    participant Main as Main BE
    participant Third as Third-party Service
    participant Account as Account Service
    participant Notify as Notification provider
    W->>A: VerifyIdentityActivity(application_id)
    A->>Main: GetApplicationIdentity(application_id)
    Main-->>A: Persisted IdentityInfo
    A->>Third: VerifyIdentity(identity retained inside Activity)
    Third-->>A: verified
    A-->>W: verified only
    alt Identity mismatch
        W->>A: UpdateApplicationStatusActivity: persist identity rejection
        A->>Main: Domain-validated conditional rejection
    else Verified
        W->>A: UpdateApplicationStatusActivity: persist pending sanctions
        A->>Main: Conditional transition
        Main-->>A: Confirm pending sanctions
        A-->>W: Persistence confirmed
        W->>A: ScreenSanctionsActivity(application_id)
        A->>Main: GetApplicationIdentity(application_id)
        Main-->>A: Persisted IdentityInfo
        A->>Third: ScreenSanctions(identity retained inside Activity)
        Third-->>A: clear
        A-->>W: clear only
        alt Clear
            W->>A: Persist APPROVED
            A->>Main: Conditional approval
            Main-->>A: Confirm APPROVED
            A-->>W: Persistence confirmed
            Note over W: PR 16 waits durably; account creation is future work
        else Match
            W->>A: Persist PENDING_HUMAN_REVIEW
            A->>Main: Conditional transition
            Main-->>A: Confirm PENDING_HUMAN_REVIEW
            A-->>W: Persistence confirmed
            Note over W: PR 16 waits durably; human review is future work
        end
    end
    opt Future: approved by automation or human review
        W->>A: Persist PENDING_ACCOUNT_CREATION
        A->>Main: Conditional transition
        W->>A: Create account
        A->>Account: CreateAccount(application_id)
        Account-->>A: Same account on retry
        W->>A: Persist completion and account association (future capability)
        A->>Main: Commit COMPLETED
    end
    W->>A: Notify persisted completion or rejection (future)
    A->>Notify: Stable notification identity
    Note over W: Close after required persistence and bounded notification handling
```

Each Main BE write uses a use-case service, domain transition, and service-owned
transaction. Workers never write application tables. Business rejection cannot
fall through into account creation. Technical failures interrupt this happy path.

## Human review Update

```mermaid
sequenceDiagram
    actor Banker
    participant Main as Main BE
    participant T as Temporal
    participant W as Workflow
    participant A as Review persistence Activity
    participant DB as PostgreSQL
    Banker->>Main: ReviewApplication(review_request_id, decision, reason)
    Main->>Main: Authenticate, authorize, validate request
    Main->>T: Update with stable review request ID
    T->>W: Execute Update handler
    W->>W: Check phase; reserve one decision before yielding
    W->>A: Persist accepted review
    A->>Main: Record review with authenticated reviewer context
    Main->>DB: WithinTx: lock, domain decision, audit, request result, status
    DB-->>Main: Commit
    Main-->>A: Durable result
    A-->>W: Persisted
    W-->>T: Update completed with durable decision result
    T-->>Main: Accepted decision and resulting status
    Main-->>Banker: ReviewApplicationResponse
    Note over W: Approval continues account creation; rejection continues notification
```

Only APPROVED/REJECTED are final choices. Competing decisions conflict; exact
request replay returns its durable result. Timeout after acceptance is uncertain:
retry the same ID/payload. Workflow guards arbitrate; Main BE locking/domain rules
and constraints enforce persistence safety. Reviewer propagation/internal audit
contracts remain future work. Required handlers finish before workflow closure.

## Startup retry and future expiration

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
executions are not recreated; startup never writes business status. Nonterminal
history loss needs operational reconciliation.

Future expiration uses a durable timer then a Main BE transaction: lock, recheck
deadline/action, and persist EXPIRED or return the committed action. Startup delay
does not reset deadlines. PR 09 introduces no timers or new enums.
