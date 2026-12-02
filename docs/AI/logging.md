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

## Terminal and review milestones (PR 17)

The Workflow logs confirmed automated approval or human review persistence with
safe application/status identifiers through its replay-aware logger. Confirmation
follows Main BE's atomic audit/request/result and terminal transaction. Review
Update acceptance is not durable confirmation. An unresolved write produces only a
sanitized reconciliation error, never a claimed business outcome.

Both review RPCs reuse ErrorInterceptor and LoggingInterceptor. Invalid input,
conflicts and cancellation are classified without request bodies, reasons, identity
or raw infrastructure errors. Logs do not implement durable audit or idempotency.
Normal closure follows required persistence and accepted-handler completion;
external cancellation may interrupt handlers. Authentication, banker management,
account creation and notification milestones remain outside scope.
