# k6 onboarding load tests

This external k6 suite submits StartApplication → AcceptTerms → SubmitIdentity
using ConnectRPC JSON over HTTP. One iteration is one attempted application
journey. Arrival rates specify **applications/second**, not HTTP requests/second.
A successful journey normally makes three requests; retries add requests.

API submission success does not prove workflow completion or terminal approval.
The script does not poll GetApplication (unimplemented), access a database, deploy,
change worker settings, inject provider faults, or delete data.

## Prerequisites and execution

Use an installed k6 with `k6/execution`, SharedArray and ES module support (offline
script loading was verified with k6 v2.4.0). No npm
packages, k6 extensions, remote imports, or external report service are required.
Use an explicitly approved disposable deployment, the Main BE HTTPS origin, and
synthetic data only. Installation, deployment and cloud load traffic require
separate approval. Run the following from the repository root only after traffic
has been approved. The examples use Bash; they are instructions, not tasks
automatically run by this PR.

Create a different output directory per run to avoid overwriting evidence:

```bash
mkdir -p loadtest/results
out=$(mktemp -d loadtest/results/run.XXXXXXXX)
run=${out##*/}
export TARGET_URL='https://YOUR-MAIN-BE-ORIGIN'
export RUN_ID="$run"
export REPORT_PREFIX="$out/summary"
export K6_WEB_DASHBOARD=true
export K6_WEB_DASHBOARD_EXPORT="$out/charts.html"
export K6_WEB_DASHBOARD_PERIOD=1s
```

Choose **one** scenario command for that directory. Create a new directory/run ID
before another run. `--console-output` captures reconciliation records, while
`--out json` captures the detailed metric stream; neither is the summary JSON.

```bash
# Smoke: 1 application/s for 10s
k6 run -e SCENARIO=smoke --log-format raw --console-output "$out/applications.jsonl" --out "json=$out/metrics.json" loadtest/onboarding.js

# Baseline: 2 applications/s for 2m
k6 run -e SCENARIO=baseline --log-format raw --console-output "$out/applications.jsonl" --out "json=$out/metrics.json" loadtest/onboarding.js

# Stress: 2/s warmup, gradual rise to 6/s, hold, return to 2/s
k6 run -e SCENARIO=stress --log-format raw --console-output "$out/applications.jsonl" --out "json=$out/metrics.json" loadtest/onboarding.js

# Spike: 2/s warmup, 1s rise to 10/s, hold 15s, return to 2/s
k6 run -e SCENARIO=spike --log-format raw --console-output "$out/applications.jsonl" --out "json=$out/metrics.json" loadtest/onboarding.js
```

Defaults are illustrative workloads, not certified capacity or approved SLOs.
Start with smoke, reconcile it, then choose rates appropriate to the deployment.
The successful path schedules four Activities per application (verification,
pending-sanctions persistence, screening, approval persistence). At the existing
10 Activity attempts/s queue limit, 2.5 applications/s is only an ideal upper bound
before retries and other traffic. The stress/spike defaults deliberately exceed
that bound. Queueing can exhaust the existing 60s Activity budget; it is not a
reason to change deadlines in this PR.

## Configuration

Set variables with `k6 run -e NAME=value` or in the shell environment. No target
defaults to localhost or a cloud endpoint: TARGET_URL is required.

| Variable | Default | Meaning |
|---|---|---|
| TARGET_URL | required | Main BE HTTP(S) origin; no credentials, path, query or fragment |
| SCENARIO | smoke | smoke, baseline, stress, spike |
| RATE | 1 smoke; 2 others | Constant rate or ramping start/warmup rate, positive integer applications/s |
| PEAK_RATE | RATE × 3 stress; × 5 spike | Ramping peak, integer at least RATE |
| DURATION | 10s smoke; 2m baseline/stress; 15s spike | Constant duration or peak hold duration |
| WARMUP_DURATION | 30s | Ramping scenario warmup |
| RAMP_DURATION | 1m stress; 1s spike | Time to reach peak |
| RECOVERY_DURATION | 30s | Time to return to RATE; arrivals stop afterward |
| PRE_ALLOCATED_VUS / MAX_VUS | 10 / 50 | Generator capacity; max must be at least preallocated |
| GRACEFUL_STOP | 30s | Allow in-flight iterations to finish after arrivals stop |
| REQUEST_TIMEOUT | 10s | HTTP timeout per attempt |
| MAX_RETRIES | 0, all scenarios | Additional attempts per API; disabled by default |
| RETRY_DELAY_SECONDS | 1 | Fixed delay between enabled client retries, 0–60 seconds |
| API_P95_MS | 2000 | Per-API p95 latency must be below this value |
| MAX_ERROR_RATE | 0.01 | Per-API failed-attempt fraction must be at most this value |
| MIN_JOURNEY_SUCCESS_RATE | 0.99 | Finished iterations with all three API responses validated |
| MAX_DROPPED_ITERATIONS | 0 | Maximum unscheduled arrivals |
| TERM_ID | loadtest-v1 | Stable nonblank terms value |
| RUN_ID | random UUID | Evidence label shared by all VUs; not an idempotency key |
| REPORT_PREFIX | loadtest/results/summary | Output prefix for summary.json and summary.html; parent must exist |

Durations use positive k6 time strings such as `500ms`, `30s`, `2m`, or `1m30s`.
Increase VU limits only when the generator is the bottleneck: dropped iterations
mean the requested arrival rate was not achieved, not successful API calls.
Monitor generator CPU/memory and disk as well as service capacity.

Client retries are separate from Temporal Activity retries. When explicitly enabled,
only transport status 0 and HTTP 408/429/500/502/503/504 retry, with a finite count.
Every attempt reuses the same serialized payload: the Start request UUID, terms,
and identity never change. Conflicts, invalid input and malformed success bodies
stop the journey. Failures may follow a committed database write; never interpret
an error as rollback. Preserve uncertain cases for reconciliation rather than
creating another application to hide the failure. Existing service/Temporal retry
policies are unchanged.

## Metrics and reports

The terminal summary and standalone HTML show all summary metrics, including
threshold submetrics. Summary JSON retains the k6 summary data and adds an explicit
interpretation warning. A failed threshold makes k6 return a nonzero exit code;
retain artifacts on failure. The HTML is self-contained and uses no CDN.

| Metric | Interpretation |
|---|---|
| api_latency, tagged api | Per-attempt HTTP duration; avg, p90/p95/p99 and extrema |
| api_requests, tagged api | Attempt count and achieved attempt throughput, including retries |
| api_errors, tagged api | Failed HTTP or response-validation fraction, including failed retry attempts |
| api_retries, tagged api | Retry attempts only; initial calls excluded |
| journey_success | Successful API submissions / completed journey iterations |
| journey_submissions | Successful submission count and achieved throughput |
| dropped_iterations | Arrivals k6 could not schedule due to VU limits |
| iterations / iteration_duration | Completed journeys and total journey duration, including client retry delays |

Requests carry constant API tags; request/application IDs are never metric tags.
Interrupted iterations may lack a journey metric: compare started intents, final
records, iterations, and k6's interrupted-iteration warning. A high journey success
rate with dropped/interrupted work is not a valid achieved-load claim. API latency
excludes retry sleep; it is not workflow completion latency.

## Fixtures and reconciliation

`fixtures.json` reuses exact government mock records 1, 3, 4 and 6. Records 2 and 5
are sanctioned and intentionally excluded. Names, dates and IDs must not be randomly
changed: the mock verifier matches them exactly. Every new journey receives a
cryptographically random UUIDv4 from k6, independent of VU/iteration/run; contact
fields can be reused because identity IDs are not globally unique across applications.
Before running, confirm fixtures still match the deployed providers and satisfy
age and expiry eligibility on the current UTC date. Fixtures will eventually
expire and must then be reviewed.
The SubmitIdentity example in api-docs.md has a different birth date from its mock
record; this suite follows the provider, not that illustrative payload.

The append-only console record stream contains `intent` before StartApplication,
`started` immediately after its successful response, and final `submission` events.
Records contain run ID, iteration, time, request ID, known application ID and final
submission outcome, without identity payloads. They are not aggregated in VU memory
or exported through teardown, so each returned ID is captured during the run.
Keep logging enabled; do not redirect it to a disposable terminal. A hard process
or disk failure can lose buffered logs, so reconcile by request ID and run window
as well. A lost Start response can leave an application without a known ID.

Extract the known IDs and preserve them with the original log. These commands
require `jq` for JSON parsing:

```bash
jq -r 'select(.applicationId != null) | .applicationId' "$out/applications.jsonl" | sort -u > "$out/application-ids.txt"
jq -r 'select(.requestId != null) | .requestId' "$out/applications.jsonl" | sort -u > "$out/request-ids.txt"
```

Use these IDs for an approved Main BE-owner read-only inspection. Join request IDs
against applications to recover IDs for uncertain starts. For every attempted ID,
account for missing records, submission failures, nonterminal state, terminal
APPROVED/REJECTED/FAILED_TECHNICAL and unresolved persistence. The expected no-fault
fixture outcome is APPROVED with non-null completed_at equal to updated_at and
no rejection metadata. Compare application_id to the Temporal Workflow ID, verify
normal completion after confirmed approval persistence, and measure end-to-end
latency from application creation to completed_at separately from API latency.
GetApplication is unimplemented; do not use it as a completion probe. Workflow
closure by itself does not establish correct terminal database state.

No database access or automatic reconciliation is built into the generator.
Read-only checks, retries of uncertain commands, resume/version-rollout checks and
cleanup are separately approved operator actions. Keep failed histories. All
generated artifacts belong under ignored `loadtest/results/`; never commit them
or credentials. A custom output path outside this directory is not automatically
ignored.

## Offline verification

This command does not send requests or start services:

```bash
k6 inspect -e TARGET_URL=https://example.invalid loadtest/onboarding.js
```

k6 inspect loads the adapter and validates exported options without running
journeys. This check does not establish live performance, networking,
Cloud Run scaling or Temporal Cloud eligibility. See the
[worker evidence checklist](../docs/worker-load-testing.md) for live acceptance.
