# Worker load tests and acceptance evidence

Use synthetic data in an approved disposable deployment. Load testing runs through a separate professional tool after deployment; this repository contains no custom Go load harness. Ordinary Go tests cover functional behavior and do not establish deployment performance.

## Deployment load testing

Use the external [k6 suite](../loadtest/README.md) against Main BE in an approved disposable deployment. It provides smoke, baseline, stress and spike arrival-rate scenarios through StartApplication, AcceptTerms and SubmitIdentity. Its configuration, commands, metrics, terminal/JSON/HTML reports and reconciliation records are described in that README. Client retries default to disabled; enabled retries preserve exact payloads and are counted separately. Offline script inspection sends no traffic and does not establish performance. Existing onboarding tests retain retry and failure-classification coverage.

## Cloud setup and observation

Deploy the real services and versioned workers using the [runbook](temporal-serverless-workers.md). Verify GCP namespace eligibility, make the tested version Current, isolate other traffic and begin with zero worker instances. Confirm the maximum is three before generating load.

Use staged traffic to demonstrate scale-out, backlog processing and scale-in. Observe requested capacity and actual instance startup/shutdown through Cloud Run and Temporal. Fast fixture responses may not saturate one instance; absence of scale-out is inconclusive if utilization never warrants it. Provider fault injection is outside PR 24. Any later controlled latency/throttling setup requires separate approval. Keep the existing Activity deadlines and record any separately approved latency/error profile.

## Monitoring and validation procedure

Record the run ID, UTC start/end, scenario and overrides, k6 version, immutable
worker build, deployment version, namespace and queue. Capture existing settings
without changing them: zero minimum, three maximum per build, 0.8 utilization,
90s scale-down stabilization, 30 Activity / 20 Workflow slots per instance and
10 Activity attempts/s shared queue dispatch. Retained builds can add capacity;
isolate or account for their traffic. Match observation windows across tools.

1. In Temporal Cloud, inspect the matching Worker Deployment Version and task
   queue before smoke. Record requested capacity, poller identities, backlog count
   and age, Activity schedule-to-start latency, attempts/timeouts and execution
   histories. Verify the expected build polls when cold-start work arrives.
2. In Google Cloud Console, inspect the matching Cloud Run **Worker Pool** instance
   count, CPU/memory, and startup/shutdown logs. Compare actual instances to
   Temporal requested capacity; the Main BE service request count is not a worker
   instance count. Also inspect Main BE and Third-party service request rates,
   latency, response errors and service instance counts. Main BE is capped at
   three instances with seven database connections each; Third-party at one.
3. In Cloud SQL, observe connections versus limits, CPU/memory, database latency,
   storage/I/O and lock waits using built-in monitoring, logs and available Query
   Insights. Correlate database pressure with Main BE errors and persistence
   Activity attempts. Avoid query logging that exposes identity payloads.
4. Reconcile smoke before baseline, then run approved stress/spike levels. For
   scale-out, record a timeline showing utilization/backlog, requested capacity
   rising to 2–3, actual instance startup and pollers on the intended version.
   Distinguish dispatch throttling from lack of worker slots: four Activity starts
   per successful application means the fixed 10/s limit can bottleneck even
   when additional instances have idle slots.
5. After traffic ends, keep observing without generating new applications. Record
   backlog count and oldest age falling to zero, throughput during draining,
   final execution outcomes and database reconciliation for all request IDs,
   including API failures and interrupted journeys. Record drain elapsed time.
   A drained task queue alone does not account for failed workflows or missing
   Signals. Cold starts/backlog consume the unchanged 60s Activity budget.
6. Wait through the configured stabilization plus controller/shutdown latency.
   Record requested capacity returning to zero, actual instance shutdown and no
   unresolved persistence. Do not promise shutdown at exactly 90s. A separate
   approved resume check can retain an application waiting for identity, observe
   zero, then submit its exact identity and verify its pinned build wakes and
   completes; the automatic three-call suite does not pause for this check.
7. For provider backpressure, compare aggregate Activity starts with the configured
   queue rate over a sustained window at one and three observed pollers, then
   separately record actual verification/sanctions RPC rates and Main BE/database
   pressure. The limit includes persistence and retry Activities, so it is not a
   provider RPC quota. Initial bursts and sampling windows need separate notes.
   If no approved provider fault setup exists, mark throttling recovery untested;
   ordinary fast mock success is not evidence of 429 recovery. In a separately
   approved fault exercise, capture transient recovery and persistent-throttle
   exhaustion within three attempts and the existing failure classification.

Preserve k6 metrics, submission records, terminal/JSON/HTML reports and correlated
console/history evidence for each run. Threshold success only establishes the
configured API submission criteria. Live scaling and successful workflow completion
require the independent evidence above; this PR does not execute those checks.

## Required evidence before deployment acceptance

| Scenario | Evidence |
|---|---|
| Cold start | Starts at zero; accepted task wakes a matching version; successful terminal persistence within existing budgets |
| Scale-out | Requested capacity rises to 2-3 and actual instance startup/polling is confirmed |
| Backlog | Queue backlog/age rises under the burst then drains; all submitted execution IDs accounted for |
| Backpressure | Aggregate dispatch remains bounded with one/three pollers; provider RPC rate and Main BE/database pressure recorded separately |
| Provider throttling | 429/ResourceExhausted retries recover; persistent throttling stops after three attempts with expected failure classification |
| Scale-in | Requested count returns to zero after stabilization; actual shutdown confirmed; no unresolved persistence |
| Resume | Start an application waiting for identity; wait for zero, then submit identity and confirm the pinned build wakes and completes |
| Version rollout | Old waiting execution resumes on its original build; new execution uses Current; retained unversioned runs keep an unversioned worker |
| Terraform drift | Full plan after Temporal resizes a pool does not reset its instance count |

Capture Temporal task queue backlog/age, history retry attempts, Workflow completion
latency, Cloud Run startup/shutdown events, service latency/errors, and database
connection pressure with built-in UI/logs. No Prometheus or custom controller is
needed. GetApplication remains unimplemented: verify terminal database/audit state
through an approved Main BE-owner read-only inspection, not from worker database
access. Workflow closure alone does not expose completed_at for independent checking.

Do not increase Activity deadlines for a benchmark. Report cold-start/backlog
timeouts and reconcile uncertain persistence. Preserve failed test histories and
synthetic application IDs for review. Cleanup of database rows, deployments, pools
or histories requires separate approval; tests do not delete business data.
