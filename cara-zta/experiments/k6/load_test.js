import http from 'k6/http';
import crypto from 'k6/crypto';
import { check } from 'k6';
import { Trend, Counter } from 'k6/metrics';

const BASE_URL = __ENV.BASE_URL || 'http://127.0.0.1:18080';
const TARGET_RPS = parseInt(__ENV.TARGET_RPS || '100', 10);
const DURATION = __ENV.DURATION || '10s';
const PRE_VUS = parseInt(__ENV.PRE_VUS || '32', 10);
const MAX_VUS = parseInt(__ENV.MAX_VUS || '128', 10);
// EVENT_PROB controls share of context-change events vs PEP enforce requests in standard mode.
const EVENT_PROB = parseFloat(__ENV.EVENT_PROB || '0.5');
// Extended options (default 0 / empty / standard preserves baseline behavior).
const MODE = __ENV.MODE || 'standard'; // 'standard' | 'revoke'
const BATCH_ATTRS = parseInt(__ENV.BATCH_ATTRS || '0', 10);
const SKIP_ATTRS = (__ENV.SKIP_ATTRS || '').split(',').filter(Boolean).map((x) => parseInt(x, 10));
const ACTIVE_ATTR_NAMES = (() => {
  const skip = new Set(SKIP_ATTRS);
  const out = [];
  for (let i = 0; out.length < 250 && i < 500; i++) {
    if (!skip.has(i)) out.push(`attr_${i}`);
  }
  return out;
})();
const HMAC_SECRET = __ENV.HMAC_SECRET || '';

const eventDuration = new Trend('cara_event_http_ms', true);
const enforceDuration = new Trend('cara_enforce_http_ms', true);
const solverLatencyMs = new Trend('cara_solver_ms', true);
const storeLatencyMs = new Trend('cara_store_ms', true);
const revokeLatencyMs = new Trend('cara_revoke_rt_ms', true);

const eventCalls = new Counter('cara_event_calls');
const enforceCalls = new Counter('cara_enforce_calls');
const eventModeFull = new Counter('cara_event_mode_full');
const eventModeInc = new Counter('cara_event_mode_inc');
const revokeBlocked = new Counter('cara_revoke_blocked');
const revokeLeaked = new Counter('cara_revoke_leaked');
const staleConflictOk = new Counter('cara_stale_conflict_ok');
const staleConflictMiss = new Counter('cara_stale_conflict_miss');

export const options = {
  scenarios: {
    load: {
      executor: 'constant-arrival-rate',
      rate: TARGET_RPS,
      timeUnit: '1s',
      duration: DURATION,
      preAllocatedVUs: PRE_VUS,
      maxVUs: MAX_VUS,
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
  },
};

// Per-VU state so every VU owns its session and produces strictly increasing signal versions.
let initialized = false;
let sessionID = '';
let ver = 1;
let ctxVer = 0;
let polVer = 1;

const expected200or403 = http.expectedStatuses(200, 403);
const expectedRevokeStatuses = http.expectedStatuses(200, 403, 409);

function jsonParams(cb) {
  const p = { headers: { 'Content-Type': 'application/json' } };
  if (cb) p.responseCallback = cb;
  return p;
}

// Builds a SignalDTO matching Go's secctx.SignObservation format byte-for-byte when HMAC_SECRET is set.
// Status Observed = 1. Timestamp uses whole ms ISO + "000000" ns string to avoid JS 53-bit int truncation.
function makeSignal(name, value, version, source, freshMs, tsISO, tsNanoStr) {
  const sig = {
    name: name,
    value: value,
    status: 'OBSERVED',
    version: version,
    source: source,
  };
  if (freshMs > 0) {
    sig.freshness_ms = freshMs;
  }
  if (HMAC_SECRET) {
    sig.timestamp = tsISO;
    const freshNs = freshMs * 1000000;
    const msg = `${name}|${value}|1|${tsNanoStr}|${version}|${source}|${freshNs}`;
    sig.mac = crypto.hmac('sha256', HMAC_SECRET, msg, 'hex');
  }
  return sig;
}

function nowStamp() {
  const ms = Date.now();
  return {
    iso: new Date(ms).toISOString(),
    nanoStr: `${ms}000000`,
  };
}

function ensureSession() {
  if (initialized) return true;
  sessionID = `k6-vu-${__VU}`;
  const isRevoke = MODE === 'revoke';
  const op = isRevoke ? 'admin' : 'write';
  const sens = isRevoke ? 'high' : 'medium';
  const ts = nowStamp();

  const payload = JSON.stringify({
    session_id: sessionID,
    request_id: `init-${__VU}`,
    subject_id: `svc-client-${__VU}`,
    resource_id: 'orders-service',
    operation: op,
    resource_sensitivity: sens,
    signals: {
      identity: makeSignal('identity', 'valid', 1, 'idp', 600000, ts.iso, ts.nanoStr),
      device: makeSignal('device', 'compliant', 1, 'edr', 600000, ts.iso, ts.nanoStr),
      network: makeSignal('network', 'trusted', 1, 'net-sensor', 600000, ts.iso, ts.nanoStr),
      behavior: makeSignal('behavior', 'normal', 1, 'ueba', 600000, ts.iso, ts.nanoStr),
      session: makeSignal('session', 'active', 1, 'session-mgr', 600000, ts.iso, ts.nanoStr),
      resource_sensitivity: makeSignal('resource_sensitivity', sens, 1, 'catalog', 0, ts.iso, ts.nanoStr),
      operation: makeSignal('operation', op, 1, 'gateway', 0, ts.iso, ts.nanoStr),
    },
  });
  const res = http.post(`${BASE_URL}/api/v1/authorize`, payload, jsonParams());
  if (res.status === 200) {
    const body = res.json();
    ctxVer = body.record.context_version;
    polVer = body.record.policy_version;
    initialized = true;
    return true;
  }
  return false;
}

function recordHeaders(res) {
  const sNs = parseFloat(res.headers['X-Cara-Solver-Ns'] || '0');
  const stNs = parseFloat(res.headers['X-Cara-Store-Ns'] || '0');
  if (!Number.isNaN(sNs)) solverLatencyMs.add(sNs / 1e6);
  if (!Number.isNaN(stNs)) storeLatencyMs.add(stNs / 1e6);
}

function runRevokeCycle() {
  const ts = nowStamp();

  // 1. Pre-compromise enforce (200 expected for immediate engines; B1_per10s may lag across cycles).
  const preRes = http.post(
    `${BASE_URL}/api/v1/sessions/${sessionID}/enforce`,
    JSON.stringify({ expected_context_version: ctxVer, expected_policy_version: polVer }),
    jsonParams(expectedRevokeStatuses)
  );
  enforceCalls.add(1);
  enforceDuration.add(preRes.timings.duration);

  // 2. Compromise event (privileged session -> hard constraint h_network_req fails -> DENY).
  ver += 1;
  const staleVc = ctxVer;
  const evRes = http.post(
    `${BASE_URL}/api/v1/sessions/${sessionID}/events`,
    JSON.stringify({
      events: [makeSignal('network', 'untrusted', ver, 'net-sensor', 600000, ts.iso, ts.nanoStr)],
    }),
    jsonParams()
  );
  check(evRes, { 'event 200': (r) => r.status === 200 });
  eventCalls.add(1);
  if (evRes.status === 200) {
    const body = evRes.json();
    ctxVer = body.record.context_version;
    polVer = body.record.policy_version;
    eventDuration.add(evRes.timings.duration);
    recordHeaders(evRes);
    if (body.mode === 'FULL') eventModeFull.add(1);
    else if (body.mode === 'INCREMENTAL') eventModeInc.add(1);
  }

  // 3. Stale V_c probe: PEP holding staleVc must not get allowed=true (409 or 403 expected).
  const staleRes = http.post(
    `${BASE_URL}/api/v1/sessions/${sessionID}/enforce`,
    JSON.stringify({ expected_context_version: staleVc, expected_policy_version: polVer }),
    jsonParams(expectedRevokeStatuses)
  );
  enforceCalls.add(1);
  if (staleRes.status === 409 || (staleRes.status === 403 && staleRes.json('version_mismatch') === true)) {
    staleConflictOk.add(1);
  } else {
    staleConflictMiss.add(1);
  }

  // 4. Current V_c revocation enforce: expects 403 Forbidden (blocked) vs 200 OK (leaked!).
  const enfRes = http.post(
    `${BASE_URL}/api/v1/sessions/${sessionID}/enforce`,
    JSON.stringify({ expected_context_version: ctxVer, expected_policy_version: polVer }),
    jsonParams(expectedRevokeStatuses)
  );
  enforceCalls.add(1);
  enforceDuration.add(enfRes.timings.duration);
  revokeLatencyMs.add(evRes.timings.duration + enfRes.timings.duration);
  if (enfRes.status === 403) {
    revokeBlocked.add(1);
  } else if (enfRes.status === 200) {
    revokeLeaked.add(1);
  }

  // 5. Restore trusted context for subsequent VU cycles.
  ver += 1;
  const ts2 = nowStamp();
  const restRes = http.post(
    `${BASE_URL}/api/v1/sessions/${sessionID}/events`,
    JSON.stringify({
      events: [makeSignal('network', 'trusted', ver, 'net-sensor', 600000, ts2.iso, ts2.nanoStr)],
    }),
    jsonParams()
  );
  eventCalls.add(1);
  if (restRes.status === 200) {
    const rb = restRes.json();
    ctxVer = rb.record.context_version;
    polVer = rb.record.policy_version;
  }
}

export default function () {
  if (!ensureSession()) return;

  if (MODE === 'revoke') {
    runRevokeCycle();
    return;
  }

  if (Math.random() < EVENT_PROB) {
    ver += 1;
    const ts = nowStamp();
    const batch = [];
    if (BATCH_ATTRS > 0) {
      const attrVal = ver % 2 === 0 ? 'ok' : 'warn';
      for (let i = 0; i < BATCH_ATTRS; i++) {
        batch.push(makeSignal(ACTIVE_ATTR_NAMES[i], attrVal, ver, 'attr-store', 600000, ts.iso, ts.nanoStr));
      }
    } else {
      const netVal = ver % 2 === 0 ? 'trusted' : 'untrusted';
      batch.push(makeSignal('network', netVal, ver, 'net-sensor', 600000, ts.iso, ts.nanoStr));
    }
    const res = http.post(
      `${BASE_URL}/api/v1/sessions/${sessionID}/events`,
      JSON.stringify({ events: batch }),
      jsonParams()
    );
    check(res, { 'event 200': (r) => r.status === 200 });
    if (res.status === 200) {
      const body = res.json();
      ctxVer = body.record.context_version;
      polVer = body.record.policy_version;
      eventDuration.add(res.timings.duration);
      eventCalls.add(1);
      recordHeaders(res);
      if (body.mode === 'FULL') eventModeFull.add(1);
      else if (body.mode === 'INCREMENTAL') eventModeInc.add(1);
    }
  } else {
    const payload = JSON.stringify({
      expected_context_version: ctxVer,
      expected_policy_version: polVer,
    });
    const cb = BATCH_ATTRS > 0 ? expected200or403 : null;
    const res = http.post(`${BASE_URL}/api/v1/sessions/${sessionID}/enforce`, payload, jsonParams(cb));
    if (BATCH_ATTRS > 0) {
      check(res, { 'enforce 200/403': (r) => r.status === 200 || r.status === 403 });
    } else {
      check(res, { 'enforce 200': (r) => r.status === 200 });
    }
    enforceDuration.add(res.timings.duration);
    enforceCalls.add(1);
    recordHeaders(res);
  }
}
