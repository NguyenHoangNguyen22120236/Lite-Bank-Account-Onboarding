# API behavior and approved direct Temporal architecture

Protobuf files in api/proto/onboarding/v1 are authoritative. PR 09 corrects the
PR 08 architecture to direct Main BE-to-Temporal SDK calls. StartApplication
persists pending terms then ensures startup. PR 10 adds post-commit TermsAccepted;
PR 11 adds post-commit IdentitySubmitted without starting Temporal.
PR 14 consumes terms then identity, verifies persisted identity, and calls the
PR 13 restricted UpdateApplicationStatus API in a separate Activity. Verified
applications proceed to PR 16 sanctions screening after pending sanctions is
confirmed. A separate status Activity persists APPROVED or PENDING_HUMAN_REVIEW,
then the workflow waits durably. Mismatch rejects and completes after persistence.
Review, GetApplication, and account processing remain staged.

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

**Purpose**: Validate and persist customer identity details for asynchronous account opening.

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
PENDING_HUMAN_REVIEW for clear=false. Both outcomes wait durably for later PRs.
Screening shares PR 14 timeout, retry, cancellation, and reconciliation policies;
eligible exhausted read-only screening failures may conditionally persist
FAILED_TECHNICAL. Uncertain status persistence never changes targets or claims
success. See retry-policy.md for failure handling and architecture.md for the
fresh-executions-only rollout; pre-PR 16 replay/reset is unsupported.

### API 6 - AccountService

#### Request

```protobuf
message CreateAccountRequest {
  string application_id = 1;
}
```

#### Response

```protobuf
message CreateAccountResponse {
  string account_id = 1;
  string account_number = 2;
}
```

<br>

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

**Purpose**: Allow the frontend and back officer to retrieve the current application status.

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

Allowed edges (APPLICATION_STATUS_ prefix omitted):

| expected_status | new_status | rejected_at_step |
|---|---|---|
| PENDING_IDENTITY_VERIFICATION | PENDING_SANCTIONS_SCREENING | Absent |
| PENDING_IDENTITY_VERIFICATION | REJECTED | IDENTITY_VERIFICATION |
| PENDING_IDENTITY_VERIFICATION | FAILED_TECHNICAL | Absent |
| PENDING_SANCTIONS_SCREENING | APPROVED | Absent |
| PENDING_SANCTIONS_SCREENING | PENDING_HUMAN_REVIEW | Absent |
| PENDING_SANCTIONS_SCREENING | FAILED_TECHNICAL | Absent |
| APPROVED | PENDING_ACCOUNT_CREATION | Absent |

`application_id` must be a non-nil UUID. Status values must be known and not
UNSPECIFIED. Rejection requires a known non-UNSPECIFIED step; every other target
requires absence. Malformed fields return InvalidArgument. Valid fields naming a
forbidden edge or a wrong rejection step return FailedPrecondition. Human review
outcomes, account completion, customer-action transitions, legacy startup edges,
self-transitions, and outgoing terminal transitions are forbidden.

The service locks the application inside WithinTx. When current status equals
expected_status, it applies the domain transition and conditionally persists all
lifecycle fields. REJECTED and FAILED_TECHNICAL set completed_at equal to updated_at;
nonterminal targets keep completed_at NULL. Only rejection stores a rejection step.
Inconsistent existing lifecycle metadata fails without repair.

After validating the requested edge, matching current target and rejection metadata
is a successful replay without UPDATE or timestamp changes. Newer states or
conflicting metadata return FailedPrecondition. There is no durable transition
ledger or historical replay guarantee. Technical-failure callers must exhaust
appropriate retries first; generic updates cannot reconcile uncertain account effects.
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

## Review completion semantics (target)

Main BE authenticates/authorizes the banker; reviewer_id is not a request field.
Only APPROVED/REJECTED are final decisions. Submit an Update with review_request_id
as stable identity. The workflow reserves one decision before yielding; a Main BE
transaction validates and persists audit, request result, and application transition
before the Update completes successfully. Exact replay returns its durable result;
changed payload or a competing decision conflicts. Timeout after acceptance is
uncertain: retry the same ID/payload. decision_accepted does not mean account
creation completed. Response status is the persisted decision result, which may
have progressed by a later GetApplication. Reviewer propagation, audit API, and
exact review RPC error mapping remain implementation decisions.

## Target lifecycle and contract gaps

Both automated clearance and human approval enter APPROVED, then
PENDING_ACCOUNT_CREATION, then COMPLETED after an account is established.
REJECTED records IDENTITY_VERIFICATION or HUMAN_REVIEW as appropriate.
FAILED_TECHNICAL is terminal, not resumable by ordinary retry. Proposed EXPIRED
is a separate terminal customer-inactivity outcome, absent from current protobuf.
Keep existing enum numbers, including legacy PENDING_WORKFLOW_START.

Target training deadlines are seven days from creation for terms and seven days
from persisted acceptance for identity. Main BE enforces them under the parent
lock; new actions at/after deadline return FailedPrecondition. Exact replay of a
committed action remains valid. Expiration Activities recheck committed data so
late Signals cannot expire timely actions. Human review does not auto-expire.
These rules and EXPIRED require later implementation/contract/schema approval.

GetApplication is the persisted business-status view, not Temporal execution or
delivery status. Its fields cannot supply identity, terms, or timestamps needed
by Activities. GetApplicationIdentity now supplies identity only. UpdateApplicationStatus cannot
persist account association, review audit, or detailed processing results.

UpdateApplicationStatus is used by PR 14 internal Activities. Main BE still owns
domain validation and transactions: expected_status does not authorize arbitrary
transitions. Current-target replay returns the established outcome; delayed writes
cannot regress newer state. Durable historical transition identities remain absent.

CreateAccount only receives application_id: GetApplicationIdentity supplies the
owned identity read, while user/customer write ownership remains unresolved.
Do not invent fields or permit
cross-service table reads. Account replay must return the same account; uncertain
side effects must be reconciled before technical failure classification.

Internal TermsAccepted/IdentitySubmitted messages carry application ID, stable
event ID, type/version, and committed reference. They are distinct from public
RPCs. PR 10 TermsAccepted carries application_id, event_id, version=1, and term_id;
the Signal name supplies the type and the application/term pair is the committed
reference. PR 11 IdentitySubmitted carries application_id, event_id, and version=1;
application_id references its single immutable identity without exposing PII.
Event identity encoding is fixed in architecture.md. Other owned-data reads and
detailed result
schemas remain future work. Notification outcome
tracking and permanent review-request replay storage also require design.
