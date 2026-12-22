// Docker phase D6: read path through the edge (docs/docker-phase.md). Constant arrival rate per stage;
// the run reports p99 per rate so the highest rate with p99 < 250 ms can be read off.
// One token hits the per-user quota (120/min, RateLimit-Policy), so most answers are 429: the run
// measures the whole request path including the Redis rate-limit round trip; 200 and 429 are both
// expected. Authenticated list of an organization's events (TOKEN = an access token of its owner, ORG = its id):
// docker run --rm -i --network l04-ref-api-go-gin_aforo -e RATE=500 -e TOKEN -e ORG grafana/k6:1.8.3@sha256:... run - < bench/k6-read.js
// TOKENS_FILE (one access token per line, mounted into the container) spreads the requests over a
// pool of members so each stays under the quota: then every answer must be 200 and the run
// measures the read itself (PostgreSQL behind two replicas, wave 2). FAILLOG=1 logs each unexpected
// answer with its epoch milliseconds (failover runs). DURATION overrides the 20 s.
import http from "k6/http";
import { check } from "k6";
import exec from "k6/execution";

const RATE = Number(__ENV.RATE || 200);
const BASE = __ENV.BASE || "http://edge:8080";
const POOL = __ENV.TOKENS_FILE ? open(__ENV.TOKENS_FILE).split(/\r?\n/).filter((t) => t) : [__ENV.TOKEN];
const EXPECTED = __ENV.TOKENS_FILE ? [200] : [200, 429];
const params = (i) => ({
  headers: { Authorization: `Bearer ${POOL[i % POOL.length]}` },
  responseCallback: http.expectedStatuses(...EXPECTED),
});

export const options = {
  scenarios: {
    read: { executor: "constant-arrival-rate", rate: RATE, timeUnit: "1s", duration: __ENV.DURATION || "20s",
            preAllocatedVUs: 50, maxVUs: 400 },
  },
  summaryTrendStats: ["med", "p(95)", "p(99)", "max"],
};

export default function () {
  // A test-wide counter: every member of the pool gets the same share (a per-VU counter overlapped
  // and pushed some members over the quota at 3,000/s, E022).
  const r = http.get(`${BASE}/api/v1/orgs/${__ENV.ORG}/events`, params(exec.scenario.iterationInTest));
  if (__ENV.FAILLOG && !EXPECTED.includes(r.status)) console.log(`fail ${Date.now()} ${r.status}`); // failover runs
  check(r, {
    expected: (res) => EXPECTED.includes(res.status),
    "status 429": (res) => res.status === 429, // the summary shows what the failures were
    "status 5xx": (res) => res.status >= 500,
    "no response": (res) => res.status === 0,
  });
}
