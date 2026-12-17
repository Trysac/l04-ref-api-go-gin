// Docker phase D6: read path through Caddy (docs/docker-phase.md). Constant arrival rate per stage;
// the run reports p99 per rate so the highest rate with p99 < 250 ms can be read off.
// One token hits the per-user quota (120/min, RateLimit-Policy), so most answers are 429: the run
// measures the whole request path including the Redis rate-limit round trip; 200 and 429 are both
// expected. Authenticated list of an organization's events (TOKEN = an access token of its owner, ORG = its id):
// docker run --rm -i --network l04-ref-api-go-gin_aforo -e RATE=500 -e TOKEN -e ORG grafana/k6:1.8.3@sha256:... run - < bench/k6-read.js
import http from "k6/http";
import { check } from "k6";

const RATE = Number(__ENV.RATE || 200);
const BASE = __ENV.BASE || "http://caddy:8080";
const PARAMS = {
  headers: { Authorization: `Bearer ${__ENV.TOKEN}` },
  responseCallback: http.expectedStatuses(200, 429),
};

export const options = {
  scenarios: {
    read: { executor: "constant-arrival-rate", rate: RATE, timeUnit: "1s", duration: "20s",
            preAllocatedVUs: 50, maxVUs: 400 },
  },
  summaryTrendStats: ["med", "p(95)", "p(99)", "max"],
};

export default function () {
  const r = http.get(`${BASE}/api/v1/orgs/${__ENV.ORG}/events`, PARAMS);
  check(r, { "200 or 429": (res) => res.status === 200 || res.status === 429 });
}
