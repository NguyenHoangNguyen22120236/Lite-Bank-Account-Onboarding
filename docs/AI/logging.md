# Process logging

Application, third-party, and worker processes use Go slog. LOG_LEVEL accepts
debug, info, warn, or error (default info). LOG_FORMAT accepts text or json
(default text). Set these in the shell or local .env; shell values take priority.
Invalid values stop startup. Errors before logging is configured use Go's default
logger on stderr.

Configured logs go to stdout. Local services show logs in their terminal; no log
file is created. For services running inside Docker, Docker captures output and
the existing make logs target displays it. Container retention depends on Docker
configuration. Temporal SDK logs use the same logger with component=temporal.

Each configured record includes time, level, msg, and service. Debug output adds
startup diagnostics. Info reports process lifecycle; error reports process failure.
Source reporting includes the emitting function, file, and line in text and JSON.
Application request failures bubble up with safe operation context using %w.
Application handlers return service errors. The logging interceptor logs RPC success
and classified failures with procedure, duration, and a valid application ID when
available, before the outer error interceptor maps errors to sanitized responses.
The logger is injected into the interceptor. Transaction errors retain safe step
context; wrapped errors identify operations, not original source lines or stack traces.
Services do not log returned request failures.
Application services log committed changes at info and exact replays, terminal
delivery skips, and Temporal acceptance at debug. Failures use safe error_kind
classifications and ordinary wrapped errors with operation context.
Transient Temporal failures are warn; reconciliation and unexpected failures are
error. Expected validation failures, conflicts, and cancellation are debug.
Cancellation and deadlines are debug. Post-commit delivery errors retain
"after commit" context in their messages; delivery failure does not undo business data.

Workflow milestones use Temporal's replay-aware workflow logger and include
application_id. Signal acceptance does not mean workflow consumption; consumption
does not mean identity verification has started. Logs never include identity data
or term text. Services receive a logger through their constructors; existing
callers that omit it use a discard logger. No new logging tests are added.
Wrapped errors preserve errors.Is matching.
Raw infrastructure errors must be sanitized by
adapters before being wrapped or logged; never attach input values to the chain.
Detailed adapter timing remains future work. Account and notification components are outside the target scope.

Do not log request bodies, identity fields, credentials, DSNs, SQL parameters, or
raw database errors. Operational logs are not durable business audit records and
do not close the gap between a database commit and Temporal delivery.

## Terminal and review milestones (PR 17 target)

Current PR 16 logs a durable wait after sanctions outcome persistence; it does not
complete approved applications. PR 17 must distinguish confirmed terminal
APPROVED/REJECTED persistence and completed_at from Workflow closure. Preserve
FAILED_TECHNICAL classifications and sanitized Workflow failures. An unresolved
write must be logged as unresolved, never as a confirmed outcome. Use replay-aware
Workflow logging and safe application/status identifiers.

Review Update acceptance is distinct from durable decision confirmation. Log
confirmation only after Main BE atomically commits audit, request result, and
terminal lifecycle fields. Exact replay, conflicting decisions, and all accepted
handlers finishing before closure should be distinguishable without logging request
bodies, optional review reason, identity, or raw dependency errors. PR 17 must keep
audit/request results in durable storage; logs cannot implement review_request_id
idempotency or replay after closure. Authentication and authorization remain outside
scope. No account creation or notification delivery milestone is required.
