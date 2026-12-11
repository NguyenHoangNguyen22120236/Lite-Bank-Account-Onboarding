// Reusable load-testing helpers. No runtime-specific imports.
export const APIS = ['StartApplication', 'AcceptTerms', 'SubmitIdentity'];
const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

export function createRequestId(_run, _iteration, bytes) {
  // Identity comes from fresh entropy, not a hash of operator-provided labels.
  // k6 supplies cryptographic bytes; other callers can use the portable fallback.
  const values = bytes ? Array.from(bytes) : Array.from({ length: 16 }, () => Math.floor(Math.random() * 256));
  values[6] = (values[6] & 15) | 64;
  values[8] = (values[8] & 63) | 128;
  const hex = values.map((v) => v.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function buildConfig(env) {
  const scenarioName = env.SCENARIO || 'smoke';
  if (!['smoke', 'baseline', 'stress', 'spike'].includes(scenarioName)) throw new Error('Unknown SCENARIO');
  const baseUrl = (env.TARGET_URL || '').replace(/\/+$/, '');
  if (!/^https?:\/\/[^\s/?#@]+(?::\d+)?$/.test(baseUrl)) throw new Error('TARGET_URL must be an HTTP(S) origin without credentials');
  const number = (name, fallback, min = 0, max = Infinity, integer = true) => {
    const value = Number(env[name] === undefined ? fallback : env[name]);
    if (!Number.isFinite(value) || value < min || value > max || (integer && !Number.isInteger(value))) throw new Error(`Invalid ${name}`);
    return value;
  };
  const duration = (name, fallback) => {
    const value = env[name] === undefined ? fallback : env[name];
    if (!/^(?:\d+(?:\.\d+)?(?:ms|s|m|h))+$/.test(value) || !/[1-9]/.test(value)) throw new Error(`Invalid ${name}`);
    return value;
  };
  const rate = number('RATE', scenarioName === 'smoke' ? 1 : 2, 1);
  const preAllocatedVUs = number('PRE_ALLOCATED_VUS', 10, 1);
  const maxVUs = number('MAX_VUS', 50, preAllocatedVUs);
  const maxRetries = number('MAX_RETRIES', 0);
  const p95 = number('API_P95_MS', 2000, 1);
  const errorRate = number('MAX_ERROR_RATE', 0.01, 0, 1, false);
  const journeyRate = number('MIN_JOURNEY_SUCCESS_RATE', 0.99, 0, 1, false);
  const dropped = number('MAX_DROPPED_ITERATIONS', 0);
  const common = { timeUnit: '1s', preAllocatedVUs, maxVUs, gracefulStop: duration('GRACEFUL_STOP', '30s') };
  let scenario;
  if (scenarioName === 'smoke' || scenarioName === 'baseline') {
    scenario = { ...common, executor: 'constant-arrival-rate', rate, duration: duration('DURATION', scenarioName === 'smoke' ? '10s' : '2m') };
  } else {
    const peak = number('PEAK_RATE', scenarioName === 'stress' ? rate * 3 : rate * 5, rate);
    scenario = {
      ...common, executor: 'ramping-arrival-rate', startRate: rate,
      stages: [
        { duration: duration('WARMUP_DURATION', '30s'), target: rate },
        { duration: duration('RAMP_DURATION', scenarioName === 'stress' ? '1m' : '1s'), target: peak },
        { duration: duration('DURATION', scenarioName === 'stress' ? '2m' : '15s'), target: peak },
        { duration: duration('RECOVERY_DURATION', '30s'), target: rate },
      ],
    };
  }
  const thresholds = {
    journey_success: [`rate>=${journeyRate}`],
    dropped_iterations: [`count<=${dropped}`],
  };
  for (const api of APIS) {
    thresholds[`api_latency{api:${api}}`] = [`p(95)<${p95}`];
    thresholds[`api_errors{api:${api}}`] = [`rate<=${errorRate}`];
    // Materialize per-API throughput in summary output, even without a gate.
    thresholds[`api_requests{api:${api}}`] = ['count>=0'];
    thresholds[`api_retries{api:${api}}`] = ['count>=0'];
  }
  const termId = env.TERM_ID || 'loadtest-v1';
  if (!termId.trim() || termId.includes('\x00')) throw new Error('Invalid TERM_ID');
  return {
    baseUrl, scenarioName, maxRetries, termId,
    timeout: duration('REQUEST_TIMEOUT', '10s'),
    retryDelay: number('RETRY_DELAY_SECONDS', 1, 0, 60, false),
    options: {
      scenarios: { [scenarioName]: scenario }, thresholds,
      summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
      // Avoid high-cardinality URL tags containing application IDs.
      systemTags: ['method', 'status', 'name', 'scenario', 'expected_response'],
    },
  };
}

export function runJourney({ baseUrl, requestId, identity, termId, maxRetries = 0,
  request, record, observe, wait, timeout = '10s', retryDelay = 1 }) {
  let applicationId;
  record({ event: 'intent', requestId });
  function call(api, payload, valid) {
    const body = JSON.stringify(payload);
    for (let attempt = 0; attempt <= maxRetries; attempt++) {
      const response = request(`${baseUrl}/onboarding.v1.ApplicationService/${api}`, body, {
        headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' },
        tags: { name: api, api }, timeout, redirects: 0,
      });
      let parsed;
      try { parsed = JSON.parse(response.body); } catch (_) { /* Invalid JSON is an API failure. */ }
      const success = response.status === 200 && !!parsed && valid(parsed);
      observe({ api, success, retry: attempt > 0, duration: response.timings ? response.timings.duration : 0 });
      if (success) return parsed;
      // Only transient transport/RPC failures retry; conflicts and malformed
      // success responses require reconciliation, never a changed payload.
      const retryable = response.status === 0 ||
        [408, 429, 500, 502, 503, 504].includes(response.status);
      if (!retryable || attempt === maxRetries) return null;
      wait(retryDelay);
    }
    return null;
  }
  const started = call('StartApplication', { requestId }, (body) => uuidPattern.test(body.applicationId));
  if (started) {
    applicationId = started.applicationId;
    record({ event: 'started', requestId, applicationId });
    const terms = call('AcceptTerms', { applicationId, termId }, (body) => body.accepted === true);
    if (terms) {
      const submitted = call('SubmitIdentity', { applicationId, identity }, (body) => body.applicationId === applicationId);
      if (submitted) {
        const result = { event: 'submission', requestId, applicationId, submitted: true };
        record(result);
        return result;
      }
    }
  }
  const result = { event: 'submission', requestId, applicationId, submitted: false };
  record(result);
  return result;
}

export function renderSummary(data, prefix = 'summary') {
  const warning = 'API submission only; workflow completion is unverified.';
  const rows = Object.entries(data.metrics || {}).map(([name, metric]) =>
    `${name}: ${JSON.stringify(metric.values)}${metric.thresholds ? ` thresholds=${JSON.stringify(metric.thresholds)}` : ''}`);
  const text = `${warning}\n${rows.join('\n')}\n`;
  const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  return {
    stdout: text,
    [`${prefix}.json`]: JSON.stringify({ ...data, interpretation: warning }, null, 2),
    [`${prefix}.html`]: `<!doctype html><html lang="en"><meta charset="utf-8"><title>Onboarding load test</title><style>body{font:16px system-ui;margin:2rem}pre{white-space:pre-wrap;overflow-wrap:anywhere}</style><h1>Onboarding API submission report</h1><pre>${escape(text)}</pre></html>`,
  };
}
