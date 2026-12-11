import http from 'k6/http';
import { sleep } from 'k6';
import crypto from 'k6/crypto';
import exec from 'k6/execution';
import { SharedArray } from 'k6/data';
import { Counter, Rate, Trend } from 'k6/metrics';
import { buildConfig, createRequestId, runJourney, renderSummary } from './core.mjs';

const config = buildConfig(__ENV);
export const options = config.options;
const fixtures = new SharedArray('approved mock identities', () => JSON.parse(open('./fixtures.json')));
const requests = new Counter('api_requests');
const retries = new Counter('api_retries');
const errors = new Rate('api_errors');
const latency = new Trend('api_latency', true);
const success = new Rate('journey_success');
const submissions = new Counter('journey_submissions');

function uuid() {
  return createRequestId('', 0, new Uint8Array(crypto.randomBytes(16)));
}

export function setup() {
  // setup runs once, avoiding different run labels in separate VU runtimes.
  return { runId: __ENV.RUN_ID || uuid() };
}

export default function (data) {
  const iteration = exec.scenario.iterationInTest;
  const result = runJourney({
    ...config, requestId: uuid(), identity: fixtures[iteration % fixtures.length],
    request: (url, body, params) => http.post(url, body, params),
    wait: sleep,
    record: (event) => console.log(JSON.stringify({ ...event, runId: data.runId, iteration, at: new Date().toISOString() })),
    observe: ({ api, success, retry, duration }) => {
      requests.add(1, { api });
      retries.add(retry ? 1 : 0, { api });
      errors.add(!success, { api });
      latency.add(duration, { api });
    },
  });
  success.add(result.submitted);
  submissions.add(result.submitted ? 1 : 0);
}

export function handleSummary(data) {
  return renderSummary(data, __ENV.REPORT_PREFIX || 'loadtest/results/summary');
}
