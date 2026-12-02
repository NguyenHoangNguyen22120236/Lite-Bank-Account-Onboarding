# API behavior and approved direct Temporal architecture

Protobuf files in api/proto/onboarding/v1 are authoritative. PR 09 corrects the
PR 08 architecture to direct Main BE-to-Temporal SDK calls. StartApplication
persists pending terms then ensures startup. PR 10 adds post-commit TermsAccepted;
PR 11 adds post-commit IdentitySubmitted without starting Temporal.
PR 14 consumes terms then identity, verifies persisted identity, and calls the
PR 13 restricted UpdateApplicationStatus API in a separate Activity. Verified
applications proceed to PR 16 sanctions screening after pending sanctions is
confirmed. A separate status Activity persists APPROVED or PENDING_HUMAN_REVIEW,
then PR 17 closes on approval or waits for human review. Mismatch rejects and completes after persistence.
Review Updates and terminal approval closure are implemented in PR 17. GetApplication remains unimplemented; account processing is outside scope.

Customer-action data/status commit through service-owned Transactor.WithinTx.
Temporal calls happen after commit. No outbox, dispatcher, delivery tables, or
background recovery are introduced. Startup failures and uncertain acknowledgments
require StartApplication retry with the same request_id. A process crash after
commit may leave an application without a workflow until retry. Successful
startup means Temporal acceptance, not business processing.

## **Service:** ApplicationService — Main BE

### API 1 — StartApplication

**Purpose:** Initialize a new application and begin tracking it.

#### Request

```protobuf
StartApplicationRequest {
  request_id: string // Client-generated non-nil UUID, reused for retries.
}
```

#### Response

```protobuf
StartApplicationResponse {
  application_id: string
  status: ApplicationStatus
}
```

A new request persists an application in `APPLICATION_STATUS_PENDING_TERMS_ACCEPTANCE`.
Reusing `request_id` returns the existing application ID and current status without
overwriting persisted data. Invalid request IDs return `InvalidArgument`; context
cancellation and deadlines return `Canceled` and `DeadlineExceeded`.
Temporal unavailability returns Unavailable; closed or inconsistent execution
returns FailedPrecondition for operational reconciliation. Other failures return
sanitized Internal. After commit, Main BE ensures startup with application_id as
Workflow ID and refreshes persisted state. Startup never advances business status.
The SDK adapter caps the request at three seconds. A timeout may follow successful
persistence/startup; retry the same request_id. Terminal replays skip Temporal.
Retained running duplicates reuse the execution; retained closed executions are
not recreated. Nonterminal history loss requires operational reconciliation.

### API 2 — AcceptTerms

**Purpose:** Record the customer's agreement to the terms before identity submission.

#### Request

```protobuf
AcceptTermsRequest {
    application_id: string
    term_id: string
}
```

#### Response

```protobuf
AcceptTermsResponse {
accepted: bool
}
```

`application_id` must be a non-nil UUID. `term_id` must not be empty,
whitespace-only, or contain NUL; its original case and whitespace are preserved.
The first acceptance atomically records the term and advances
`PENDING_TERMS_ACCEPTANCE` to `PENDING_IDENTITY_SUBMISSION`.
This flow permits one distinct term per application. Repeating the same recorded
term at any later state preserves persisted data. Nonterminal replay redelivers
TermsAccepted and returns `accepted=true` after Temporal accepts delivery;
terminal replay returns `accepted=true` without signaling.
A different recorded term returns `AlreadyExists`; an invalid transition or
an acceptance already present in the initial state returns `FailedPrecondition`.
Invalid input returns `InvalidArgument`, an absent application returns `NotFound`,
and database failures return sanitized `Internal` errors. Cancellation and
deadlines return `Canceled` and `DeadlineExceeded` when observed by the request;
errors after commit do not imply rollback. PR 10 sends TermsAccepted directly
after successful commit with application_id as Workflow ID and caller context
capped at three seconds. Transient delivery failures return `Unavailable`;
missing/closed targets return `FailedPrecondition` for reconciliation. Unknown
delivery failures return sanitized `Internal`. Replay the exact application_id
and term_id after failed/uncertain delivery; acceptance is not rolled back.
An uncertain commit makes no intentional delivery; exact replay resolves it.
No background recovery or implicit workflow startup occurs. If startup is missing,
retry StartApplication with its original request_id before replaying AcceptTerms.
Temporal acceptance does not mean workflow processing has completed.

### API 3 — SubmitIdentity

**Purpose**: Validate and persist customer identity details for asynchronous onboarding checks.

PR 09 removes startup from SubmitIdentity. Identity and
PENDING_IDENTITY_VERIFICATION commit atomically. PR 11 sends IdentitySubmitted
after successful commit. This status means ready for verification, not that
processing has started. Success reports persisted status. No startup or background
delivery occurs here; nonterminal success confirms Signal acceptance, not processing.

`application_id` must be a non-nil UUID and `identity` must be present. ID number
must contain exactly 12 ASCII digits, full name must be nonblank, and phone must
be nonblank with at most 20 Unicode characters. String fields must contain no NUL.
Dates must be real calendar dates in strict `YYYY-MM-DD` form, with year at least 1.
The applicant must be at least 18 and ID expiry must be strictly later than today,
using UTC calendar dates. February 29 birthdays reach the next age on March 1 in
non-leap years. No additional phone or email format validation is imposed.

Identity insertion and the transition from `PENDING_IDENTITY_SUBMISSION` to
`PENDING_IDENTITY_VERIFICATION` commit atomically under an application-row lock. Submitted
values are preserved exactly, including whitespace, case, and absent versus present
empty email. Replaying the exact stored identity leaves identity unchanged and
returns the persisted current application status without business writes, even if the ID has since
expired. Structural validation still applies; current age/expiry checks apply only
to first submissions. Changing any identity field, including expiry or email
presence, conflicts. This API does not edit an already submitted identity.

Exact nonterminal replay redelivers IdentitySubmitted after its read-only
transaction commits; terminal replay skips Temporal. The caller context is capped
at three seconds. Transient delivery failures return `Unavailable`; missing/closed
targets return reconciliation `FailedPrecondition`; unknown failures return
sanitized `Internal`. Cancellation/deadline codes are preserved. Delivery errors
never undo committed identity/status. Retry with the same application_id and exact
identity. If startup is missing, first retry StartApplication with its original
request_id; replay AcceptTerms if its delivery is missing. Uncertain commit makes
no intentional Signal call. No automatic recovery or closed-run restart occurs.

Invalid input returns `InvalidArgument`; missing application returns `NotFound`;
conflicting identity returns `AlreadyExists`. Invalid transitions, including an
identity already present at either pre-submission status, return
`FailedPrecondition` without repairing data. Database failures return sanitized
`Internal` errors; cancellation and deadlines return `Canceled` and
`DeadlineExceeded`. Successful responses contain the persisted application ID and
status.

#### Request

```protobuf
SubmitIdentityRequest {
  application_id: string
  identity: IdentityInfo
}
```

#### Response

```protobuf
SubmitIdentityResponse {
  application_id: string
  status: ApplicationStatus
}
```

#### Example request

```json
{
  "application_id": "58ad37d4-7256-4416-9948-2c0e5cbad837",
  "identity": {
    "id_number": "079123456789",
    "full_name": "Nguyen Van A",
    "date_of_birth": "2002-05-15",
    "id_expiry_date": "2032-05-15",
    "phone_number": "0901234567",
    "email": "example@email.com"
  }
}
```

#### Example response

```json
{
  "application_id": "58ad37d4-7256-4416-9948-2c0e5cbad837",
  "status": "APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION"
}
```

<br>

## **Service:** Internal third-party APIs

### API 4 — VerifyIdentity

**Purpose**: Check whether the customer's identity is valid against mock government data.

#### Request

```protobuf
VerifyIdentityRequest {
    identity: IdentityInfo
}
```

#### Response

```protobuf
VerifyIdentityResponse {
    verified: bool
}
```

PR 07 implements `/onboarding.v1.ThirdPartyService/VerifyIdentity` through a
ConnectRPC handler, service, and injected mock provider. It does not persist
results or change application state.

The intended internal protocol is **gRPC over HTTP/2**, served by the existing
generated ConnectRPC handler. Locally, port `8081` accepts unencrypted HTTP/2
(h2c); the current server enables only unencrypted HTTP/2, including `/health`. No separate REST endpoint or native
gRPC handler is introduced. Generated Go clients select gRPC with
`connect.WithGRPC()` and use an HTTP/2-capable transport.

`identity` must be present. ID number must contain exactly 12 ASCII digits;
name and phone must be nonblank, with phone at most 20 Unicode characters.
All strings must be valid UTF-8 and NUL-free. Dates must be real calendar dates
in strict `YYYY-MM-DD` form with year at least 1. Email is optional without
format validation. Values are preserved exactly. Age and current expiry
eligibility remain Main BE rules; this API uses no clock.

The mock contains seven synthetic government records:

| ID number | Full name | Date of birth | ID expiry date |
|---|---|---|---|
| `000000000001` | `Mock Citizen` | `1990-01-01` | `2040-01-01` |
| `000000000002` | `Mock Citizen Two` | `1985-06-15` | `2041-06-15` |
| `000000000003` | `Mock Citizen Three` | `1995-03-20` | `2042-03-20` |
| `000000000004` | `Mock Citizen Four` | `2000-09-10` | `2043-09-10` |
| `000000000005` | `Mock Citizen Five` | `1988-12-25` | `2044-12-25` |
| `000000000006` | `Mock Citizen Six` | `1992-02-29` | `2044-02-29` |
| `079123456789` | `Nguyen Van A` | `2000-05-15` | `2032-05-15` |

All four fields must match exactly. Unknown IDs or mismatches return RPC success
with `verified=false`, a business verification failure. No trimming or case
normalization occurs: ` Mock Citizen ` is structurally valid but does not match.
Phone and email do not affect matching. Immutable fixture data makes duplicate
and concurrent calls safe without idempotency keys.

| Condition | Connect result |
|---|---|
| Exact mock match | Success, `verified=true` |
| Unknown ID or field mismatch | Success, `verified=false` |
| Missing or malformed identity | `InvalidArgument`, provider not called |
| Caller cancellation / deadline | `Canceled` / `DeadlineExceeded` |
| Provider unavailable | `Unavailable` |
| Other technical failure | `Internal` |

Technical errors are sanitized and take precedence over any boolean result.
The caller context is forwarded without retries. Technical failures are tested
with injected provider fakes, rather than special IDs. ScreenSanctions is
implemented separately in PR 15.

Example request:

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

Example response: `{"verified":true}`. Changing the ID to `000000000999`
produces `verified=false` without an RPC error (the default false field may be
omitted in protobuf JSON).

Corresponding requests for the other six records (send each object separately):

```json
{"identity":{"idNumber":"000000000002","fullName":"Mock Citizen Two","dateOfBirth":"1985-06-15","idExpiryDate":"2041-06-15","phoneNumber":"0900000000"}}
```

```json
{"identity":{"idNumber":"000000000003","fullName":"Mock Citizen Three","dateOfBirth":"1995-03-20","idExpiryDate":"2042-03-20","phoneNumber":"0900000000"}}
```

```json
{"identity":{"idNumber":"000000000004","fullName":"Mock Citizen Four","dateOfBirth":"2000-09-10","idExpiryDate":"2043-09-10","phoneNumber":"0900000000"}}
```

```json
{"identity":{"idNumber":"000000000005","fullName":"Mock Citizen Five","dateOfBirth":"1988-12-25","idExpiryDate":"2044-12-25","phoneNumber":"0900000000"}}
```

```json
{"identity":{"idNumber":"000000000006","fullName":"Mock Citizen Six","dateOfBirth":"1992-02-29","idExpiryDate":"2044-02-29","phoneNumber":"0900000000"}}
```

```json
{"identity":{"idNumber":"079123456789","fullName":"Nguyen Van A","dateOfBirth":"2000-05-15","idExpiryDate":"2032-05-15","phoneNumber":"0901234567","email":"example@email.com"}}
```

### API 5 — ScreenSanctions

**Purpose**: Check whether the identity requires further sanctions review.

#### Request

```protobuf
ScreenSanctionsRequest {
    identity: IdentityInfo
}
```

#### Response

```protobuf
ScreenSanctionsResponse {
    clear: bool
}
```

PR 15 implements `/onboarding.v1.ThirdPartyService/ScreenSanctions` through the
existing ConnectRPC handler over gRPC/HTTP/2 (local h2c on port `8081`). It reuses
the IdentityInfo contract and the same structural validation as VerifyIdentity,
preserving all submitted values and optional email presence. Age and current
expiry eligibility remain Main BE responsibilities.

The stateless mock sanctions provider matches **ID number only**, exactly:

| Sanctioned ID | Corresponding synthetic identity fixture |
|---|---|
| `000000000002` | Mock Citizen Two, born `1985-06-15`, expiry `2041-06-15` |
| `000000000005` | Mock Citizen Five, born `1988-12-25`, expiry `2044-12-25` |

Both IDs return success with `clear=false`, even if other identity fields differ.
All other structurally valid IDs return success with `clear=true`, including
unknown IDs. Name, birth date, expiry, phone, and email do not affect matching.
The fixed synthetic list is a training fixture, not a real sanctions dataset.
The provider uses no clock, network, mutable shared data, or failure-triggering IDs.
Repeated and concurrent calls have identical results without idempotency keys.

| Condition | Connect result |
|---|---|
| No sanctions match | Success, `clear=true` |
| Sanctions match | Success, `clear=false` |
| Missing or malformed identity | `InvalidArgument`, provider not called |
| Caller cancellation / deadline | `Canceled` / `DeadlineExceeded` |
| Provider unavailable | `Unavailable` |
| Other technical failure | `Internal` |

Technical errors override any boolean result and use sanitized messages; identity
payloads and raw provider errors are not logged. The service forwards the caller
context with one provider call and no retry loop. Technical failures are tested
through an injected Mockery-generated provider mock.

Example match request (use the existing gRPC client/import configuration):

```json
{"identity":{"idNumber":"000000000002","fullName":"Mock Citizen Two","dateOfBirth":"1985-06-15","idExpiryDate":"2041-06-15","phoneNumber":"0900000000"}}
```

Response: `{"clear":false}` (protobuf JSON may omit the default false field).
The API 4 fixture `000000000001` returns `{"clear":true}` when submitted to
ScreenSanctions. A match is a successful business result, not automatic rejection.
This RPC performs no persistence or application status changes. PR 16 calls it
through the existing ThirdParty worker client. ScreenSanctionsActivity receives
only application_id, retrieves persisted identity and screens within the same
attempt, and returns only clear. Identity never enters workflow history or logs.
After confirmed pending-sanctions persistence, the workflow screens, then uses
UpdateApplicationStatusActivity separately to persist APPROVED for clear=true or
PENDING_HUMAN_REVIEW for clear=false. PR 17 persists terminal APPROVED with completed_at and closes after confirmation; a match waits for review.
Screening shares PR 14 timeout, retry, cancellation, and reconciliation policies;
eligible exhausted read-only screening failures may conditionally persist
FAILED_TECHNICAL. Uncertain status persistence never changes targets or claims
success. See retry-policy.md for failure handling and architecture.md for the
fresh-executions-only rollout; pre-PR 16 replay/reset is unsupported.

### Legacy API 6 — AccountService (outside target scope)

The existing account.proto CreateAccount contract and generated files remain
unchanged for compatibility. Account creation, account-number generation, related
Activities, and customer/user/account management are outside the target scope;
no implementation or deployment is required. Existing API numbers are retained
for references, without promoting this legacy API to a future requirement.

## Back Officer APIs

### API 7 — ReviewApplication

**Purpose**: Approve or reject an application in PENDING_HUMAN_REVIEW through a Temporal Update (target).

#### Request

```protobuf
ReviewApplicationRequest {
    application_id: string
    decision: HumanReviewDecision
    optional reason: string
    review_request_id: string
}
```

#### Response

```protobuf
ReviewApplicationResponse {
    application_id: string
    decision_accepted: bool
    status: ApplicationStatus
}
```

<br>

## Customer Progress Checking

### API 8 — GetApplication

**Purpose**: Allow the frontend and back officer to retrieve the current application status. This RPC remains unimplemented; the retained account_number field is outside target behavior.

#### Request

```protobuf
GetApplicationRequest {
  string application_id = 1;
}
```

#### Response

```protobuf
GetApplicationResponse {
  string application_id = 1;
  ApplicationStatus status = 2;
  optional string account_number = 3;
  optional RejectedAtStep rejected_at_step = 4;
}
```

### API 9 — UpdateApplicationStatus

**Purpose**: Allow Temporal Activities to persist workflow progress and business outcomes.

#### Request
```protobuf
message UpdateApplicationStatusRequest {
  string application_id = 1;
  ApplicationStatus expected_status = 2;
  ApplicationStatus new_status = 3;
  optional RejectedAtStep rejected_at_step = 4;
}
```

#### Response
```protobuf
message UpdateApplicationStatusResponse {
  string application_id = 1;
  ApplicationStatus status = 2;
}
```


PR 13 implements this internal RPC through the existing ConnectRPC route. Main BE
supports gRPC over unencrypted HTTP/2 (h2c), alongside HTTP/1 Connect clients, on
port 8080. Generated clients select gRPC with `connect.WithGRPC()` and an HTTP/2
transport. Authentication and authorization are outside this PR.

Allowed generic edges (APPLICATION_STATUS_ prefix omitted):

| expected_status | new_status | rejected_at_step |
|---|---|---|
| PENDING_IDENTITY_VERIFICATION | PENDING_SANCTIONS_SCREENING | Absent |
| PENDING_IDENTITY_VERIFICATION | REJECTED | IDENTITY_VERIFICATION |
| PENDING_IDENTITY_VERIFICATION | FAILED_TECHNICAL | Absent |
| PENDING_SANCTIONS_SCREENING | APPROVED | Absent |
| PENDING_SANCTIONS_SCREENING | PENDING_HUMAN_REVIEW | Absent |
| PENDING_SANCTIONS_SCREENING | FAILED_TECHNICAL | Absent |

`application_id` must be a non-nil UUID. Status values must be known and not
UNSPECIFIED. Rejection requires a known non-UNSPECIFIED step; every other target
requires absence. Malformed fields return InvalidArgument. Valid fields naming a
forbidden edge or a wrong rejection step return FailedPrecondition. Human review
outcomes, customer-action transitions, legacy startup edges,
self-transitions, and outgoing terminal transitions are forbidden.

The service locks the application inside WithinTx. When current status equals
expected_status, it applies the domain transition and conditionally persists all
lifecycle fields. REJECTED and FAILED_TECHNICAL set completed_at equal to updated_at;
APPROVED also sets completed_at equal to updated_at. Nonterminal targets keep it NULL; APPROVED has no outgoing edge. Human review outcomes require dedicated atomic audit/request-result persistence, not this generic API. Only rejection stores a rejection step.
Inconsistent existing lifecycle metadata fails without repair.

After validating the requested edge, matching current target and rejection metadata
is a successful replay without UPDATE or timestamp changes. Newer states or
conflicting metadata return FailedPrecondition. There is no durable transition
ledger or historical replay guarantee. Technical-failure callers must exhaust
appropriate retries first; an uncertain status write must not be replaced by a different target.
Missing applications return NotFound. Database errors return sanitized Internal;
context cancellation/deadlines retain Canceled/DeadlineExceeded. Uncertain commit
is resolved by retrying the same payload; an error does not prove rollback.

### API 10 — GetApplicationIdentity (internal)

```protobuf
message GetApplicationIdentityRequest {
  string application_id = 1;
}

message GetApplicationIdentityResponse {
  IdentityInfo identity = 1;
}
```

PR 14 VerifyIdentityActivity retrieves persisted identity using the application ID through
the same service and internal gRPC transport. The ID must be a non-nil UUID or the
RPC returns InvalidArgument. One ApplicationRepository.GetIdentity query reads
through the pool without starting a transaction; existing caller transactions
remain honored. No identity returns NotFound, both for an absent application and
an application awaiting submission. No application lookup or additional SQL is needed.

Success preserves stored strings and optional email presence. Reads work at any
status and do not revalidate age/current expiry or change timestamps. Database and
context errors follow the same sanitized codes as status updates. Identity payloads
are never logged. SubmitIdentity retains its existing parent lock and transaction.

## Review completion semantics (PR 17)

ReviewApplication is implemented through a dedicated service. Both IDs must be
non-nil UUIDs, compared canonically. Only APPROVED/REJECTED decisions are valid.
Reason is optional, UTF-8 and NUL-free, preserved exactly. Absent differs from
present-empty; there is no trimming, mandatory rejection reason or arbitrary limit.

The entire operation uses the caller deadline capped at ten seconds. Main BE
resolves durable replay before checking new-review eligibility; new requests must
target PENDING_HUMAN_REVIEW. It submits a Temporal Update with application_id as
Workflow ID and globally unique review_request_id as Update ID, waits for Completed,
then verifies the stored original command/result before returning success. This
comparison is mandatory even for a cached Temporal success. Exact replay returns
the original result after closure without requiring Temporal.

| Condition | RPC code |
|---|---|
| Malformed IDs, decision or reason | InvalidArgument |
| Missing application | NotFound |
| Changed payload, competing review or cross-application request-ID reuse | AlreadyExists |
| Invalid state or missing/closed Workflow without durable result | FailedPrecondition |
| Unavailable delivery | Unavailable |
| Cancellation / deadline | Canceled / DeadlineExceeded |
| Database or unexpected failure | Sanitized Internal |

Timeout after acceptance is uncertain. Retry the same ID and payload; never change
the intended outcome to force acceptance. No manual retry loop or background
reconciliation is introduced. decision_accepted means confirmed durable persistence,
not merely Update acceptance. Authentication and reviewer/user management are outside scope.

### API 11 — RecordApplicationReview (internal)

Request: application_id, review_request_id, final HumanReviewDecision, optional reason.
Response: original_request (ReviewApplicationRequest), original_result
(ReviewApplicationResponse), reviewed_at (google.protobuf.Timestamp).

RecordReviewActivity calls this RPC over the existing gRPC/HTTP2 transport. Main BE
owns the transaction and Application aggregate repository: lock parent, resolve
replay/conflict, validate domain transition, insert application_reviews and update
terminal lifecycle fields atomically. Approval stores APPROVED with no rejection
step; rejection stores REJECTED at HUMAN_REVIEW. reviewed_at, updated_at and
completed_at share one UTC microsecond-precision timestamp. Exact replay writes
nothing and preserves the original result and timestamps. The Worker never writes SQL.

The Activity uses 10-second attempts, a 60-second total budget and at most three
attempts, with 1s initial backoff, coefficient 2 and 10s maximum interval. Retry the
identical command. An unresolved or inconsistent result never becomes success or
FAILED_TECHNICAL. Keep the reserved decision, finish accepted handlers with a
sanitized error, and fail the Workflow as ReviewPersistenceUnresolved after handlers
finish. Resolve a committed result through public replay; otherwise reconcile operationally.
## Target lifecycle and contract gaps

Identity verification success advances to PENDING_SANCTIONS_SCREENING; mismatch
advances to terminal REJECTED at IDENTITY_VERIFICATION. Sanctions clearance ends
directly at terminal APPROVED; a match advances to PENDING_HUMAN_REVIEW. Human
approval ends at terminal APPROVED; human rejection ends at terminal REJECTED at
HUMAN_REVIEW. APPROVED, REJECTED, and FAILED_TECHNICAL are terminal business
outcomes. Persist completed_at equal to updated_at atomically with terminal
lifecycle fields; exact replay preserves timestamps. Normal Workflow closure
requires confirmed terminal persistence and finished accepted Update handlers.
Confirmed FAILED_TECHNICAL preserves sanitized Workflow failure. Unresolved writes
require reconciliation without claiming persistence or changing targets.

Keep all existing enum numbers and database enum values. COMPLETED (8),
PENDING_WORKFLOW_START (9), and PENDING_ACCOUNT_CREATION (10) are legacy values,
never new transition targets. The generic matrix above contains no account
transitions. Domain guards, startup
successful-closure checks, Signal terminal suppression, and tests are aligned
with terminal APPROVED. Existing APPROVED rows with NULL completed_at and
running PR 16 histories require an approved disposition before fresh-execution
rollout. Do not replay/reset them with this Worker or backfill them automatically.
Deploy the additive migration and Main BE before the new Worker; see architecture.md.

GetApplication remains unimplemented. Its contract is a persisted business-status
view, not Workflow execution/delivery status. The optional account_number field
remains in protobuf solely as a compatibility artifact outside target behavior;
it must not require account creation or lookup. completed_at is not exposed by
current protobuf. GetApplicationIdentity supplies immutable identity only.
Generic status updates cannot persist review audit/request results or provide
historical transition replay; expected_status does not authorize arbitrary edges.

Expiration is optional later work outside core PR 17 and currently unimplemented.
Previously proposed seven-day terms/identity deadlines require separate approval,
as does additive EXPIRED contract/schema support. Any approved design must use
durable timers and Main BE checks against persisted deadlines under the parent
lock, preserve exact replay, and let timely committed actions win over delayed
Signals. Human review has no automatic expiry.
Internal TermsAccepted/IdentitySubmitted messages carry application ID, stable
event ID, type/version, and committed reference. They are distinct from public
RPCs. PR 10 TermsAccepted carries application_id, event_id, version=1, and term_id;
the Signal name supplies the type and the application/term pair is the committed
reference. PR 11 IdentitySubmitted carries application_id, event_id, and version=1;
application_id references its single immutable identity without exposing PII.
Event identity encoding is fixed in architecture.md. Durable review-request storage and internal persistence are implemented in PR 17. Notification delivery and SendGrid are outside scope.
