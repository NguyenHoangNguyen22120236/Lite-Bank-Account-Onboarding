# Worker load tests and acceptance evidence

Use synthetic data in an approved disposable deployment. Load testing runs through a separate professional tool after deployment; this repository contains no custom Go load harness. Ordinary Go tests cover functional behavior and do not establish deployment performance.

## Deployment load testing

Run a separate professional load-testing tool against Main BE after deploying to an approved disposable cloud environment. Generate staged traffic through StartApplication, AcceptTerms and SubmitIdentity, using synthetic fixtures and stable request IDs for retries. Capture request rates, latency and errors alongside Temporal backlog/history and Cloud Run instance observations. Local load tests are not included. Existing onboarding unit tests retain retry and failure-classification coverage.

## Cloud setup and observation

Deploy the real services and versioned workers using the [runbook](temporal-serverless-workers.md). Verify GCP namespace eligibility, make the tested version Current, isolate other traffic and begin with zero worker instances. Confirm the maximum is three before generating load.

Use staged traffic to demonstrate scale-out, backlog processing and scale-in. Observe requested capacity and actual instance startup/shutdown through Cloud Run and Temporal. Fast fixture responses may not saturate one instance; use an approved synthetic provider with controlled latency and rate-limit responses to exercise scaling and retries. Keep the existing Activity deadlines and record the injected latency/error profile.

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
