// Docker phase D6, wave 2: write contention on one organization (docs/docker-phase.md). Needs the
// stack in test mode (compose.test.yaml): setup() creates an owner, a venue, EVENTS published events
// of capacity 10,000 and a pool of MEMBERS members of ORG through /__test__/users. Each iteration
// books one seat for a distinct (member, event) pair, spread round-robin over the events, so every
// request is a real booking (201) and every member stays under the 120/min quota. All bookings share one organization: on
// PostgreSQL every mutation locks the organization row (ADR 0007), which is what this measures.
// docker run --rm -i --network l04-ref-api-go-gin_aforo -e RATE=200 -e ORG grafana/k6:1.8.3@sha256:... run - < bench/k6-book.js
import http from "k6/http";
import { check } from "k6";
import exec from "k6/execution";

const RATE = Number(__ENV.RATE || 100);
const BASE = __ENV.BASE || "http://caddy:8080";
const ORG = __ENV.ORG;
const EVENTS = Number(__ENV.EVENTS || 20);
const MEMBERS = Number(__ENV.MEMBERS || 2000);
const DURATION = __ENV.DURATION || "20s";
const JSON_HDR = { "Content-Type": "application/json" };

export const options = {
  setupTimeout: "120s",
  scenarios: {
    book: { executor: "constant-arrival-rate", rate: RATE, timeUnit: "1s", duration: DURATION,
            preAllocatedVUs: 50, maxVUs: 400 },
  },
  summaryTrendStats: ["med", "p(95)", "p(99)", "max"],
};

function users(role, count, prefix) {
  const out = [];
  for (let left = count, i = 0; left > 0; left -= 1000, i += 1) {
    const r = http.post(`${BASE}/__test__/users`, JSON.stringify(
      { orgId: ORG, count: Math.min(1000, left), emailPrefix: `${prefix}${i}`, role }), { headers: JSON_HDR });
    if (r.status !== 201 && r.status !== 200) throw new Error(`test users: ${r.status} ${r.body}`);
    out.push(...r.json("users").map((u) => u.accessToken));
  }
  return out;
}

export function setup() {
  const run = `${Date.now()}`;
  const [owner] = users("owner", 1, `bookowner${run}`);
  const auth = { ...JSON_HDR, Authorization: `Bearer ${owner}` };
  const venue = http.post(`${BASE}/api/v1/orgs/${ORG}/venues`, JSON.stringify(
    { name: `Bench hall ${run}`, timezone: "UTC" }), { headers: auth });
  if (venue.status !== 201) throw new Error(`venue: ${venue.status} ${venue.body}`);
  // after the test-mode clock (AFORO_CLOCK_FIXED 2027-03-01, compose.test.yaml)
  const start = new Date(__ENV.START || "2027-06-01T10:00:00Z");
  const end = new Date(start.getTime() + 2 * 3600 * 1000);
  const events = [];
  for (let i = 0; i < EVENTS; i += 1) {
    const e = http.post(`${BASE}/api/v1/orgs/${ORG}/events`, JSON.stringify({ venueId: venue.json("id"),
      title: `Bench ${run} ${i}`, start: start.toISOString(), end: end.toISOString(), capacity: 10000 }),
    { headers: auth });
    if (e.status !== 201) throw new Error(`event: ${e.status} ${e.body}`);
    const p = http.post(`${BASE}/api/v1/orgs/${ORG}/events/${e.json("id")}/publish`, null,
      { headers: { ...auth, "If-Match": e.headers.Etag } });
    if (p.status !== 200) throw new Error(`publish: ${p.status} ${p.body}`);
    events.push(e.json("id"));
  }
  return { events, members: users("member", MEMBERS, `bookm${run}`) };
}

export default function (data) {
  const k = exec.scenario.iterationInTest;
  const member = data.members[k % data.members.length];
  // consecutive requests go to different events (MEMBERS a multiple of EVENTS keeps pairs distinct)
  const event = data.events[(k + Math.floor(k / data.members.length)) % data.events.length];
  const r = http.post(`${BASE}/api/v1/orgs/${ORG}/events/${event}/bookings`, JSON.stringify({ seats: 1 }), {
    headers: { ...JSON_HDR, Authorization: `Bearer ${member}`, "Idempotency-Key": crypto.randomUUID() },
    responseCallback: http.expectedStatuses(201),
  });
  check(r, {
    created: (res) => res.status === 201,
    "status 409": (res) => res.status === 409,
    "status 429": (res) => res.status === 429,
    "status 5xx": (res) => res.status >= 500,
    "no response": (res) => res.status === 0,
  });
}
