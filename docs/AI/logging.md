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
Application handlers log the internal error once before mapping it to a sanitized
RPC response. Transaction errors include the failed step in the wrapped context.
The source points to the handler's logging line; the error chain identifies the
underlying operations, not their original source lines or a stack trace.
Services do not log returned request failures. The handler helper only classifies
errors and builds fields; the handler methods emit the records directly.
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
Handlers receive a logger through their constructor, defaulting to slog.Default
for existing callers. Wrapped errors preserve errors.Is matching.
Raw infrastructure errors must be sanitized by
adapters before being wrapped or logged; never attach input values to the chain.
Request interceptors and detailed adapter timing remain future work. Account
remains a placeholder.

Do not log request bodies, identity fields, credentials, DSNs, SQL parameters, or
raw database errors. Operational logs are not durable business audit records and
do not close the gap between a database commit and Temporal delivery.
