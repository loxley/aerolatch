"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
const core = require(path.join(__dirname, "..", "internal", "trackweb", "assets", "live_core.js"));

function closeTo(actual, expected, tolerance) {
  assert.ok(Math.abs(actual - expected) <= tolerance, `${actual} not within ${tolerance} of ${expected}`);
}

test("formatAge rejects null, undefined, NaN and negative values", function () {
  for (const value of [null, undefined, NaN, -1, -1000, Infinity, -Infinity, "not-a-number"]) {
    assert.equal(core.formatAge(value), "unavailable", `value ${String(value)}`);
  }
  assert.equal(core.formatAge(0), "<1 s");
  assert.equal(core.formatAge(999), "<1 s");
  assert.equal(core.formatAge(1000), "1 s");
  assert.equal(core.formatAge(1500), "1 s");
  assert.equal(core.formatAge(65000), "1m 5s");
});

test("formatOnGround distinguishes airborne, on-ground and unknown values", function () {
  assert.equal(core.formatOnGround(true), "on ground");
  assert.equal(core.formatOnGround(false), "airborne");
  assert.equal(core.formatOnGround(null), "unavailable");
  assert.equal(core.formatOnGround(undefined), "unavailable");
});

test("effectiveLastFix shows newest retained fix when current fix is absent", function () {
  assert.deepEqual(core.effectiveLastFix(null), { time_utc: "unavailable", time_ms: null });
  assert.deepEqual(
    core.effectiveLastFix({ awaiting_first_snapshot: true, telemetry: { fix_time_utc: "early" }, fixes: [{ time_utc: "fix", time_ms: 1 }] }),
    { time_utc: "unavailable", time_ms: null }
  );
  const noCurrent = {
    awaiting_first_snapshot: false,
    telemetry: { has_current_fix: false, fix_time_utc: "unavailable", fix_time_ms: null },
    fixes: [
      { id: 1, time_utc: "2026-12-26T12:00:00Z", time_ms: 1000 },
      { id: 2, time_utc: "2026-12-26T12:00:10Z", time_ms: 11000 },
    ],
  };
  assert.deepEqual(core.effectiveLastFix(noCurrent), {
    time_utc: "2026-12-26T12:00:10Z",
    time_ms: 11000,
  });
  const current = {
    awaiting_first_snapshot: false,
    telemetry: { has_current_fix: true, fix_time_utc: "2026-12-26T12:00:20Z", fix_time_ms: 21000 },
    fixes: [{ id: 1, time_utc: "2026-12-26T12:00:00Z", time_ms: 1000 }],
  };
  assert.deepEqual(core.effectiveLastFix(current), {
    time_utc: "2026-12-26T12:00:20Z",
    time_ms: 21000,
  });
  assert.deepEqual(
    core.effectiveLastFix({ awaiting_first_snapshot: false, telemetry: {}, fixes: [] }),
    { time_utc: "unavailable", time_ms: null }
  );
  assert.deepEqual(
    core.effectiveLastFix({
      awaiting_first_snapshot: false,
      telemetry: { last_recorded_fix_time_utc: "2026-12-26T12:00:30Z", last_recorded_fix_time_ms: 31000 },
      fixes: [],
    }),
    { time_utc: "2026-12-26T12:00:30Z", time_ms: 31000 }
  );
});

test("reprojectFixes matches server projection for antimeridian fixes and updates stale coordinates", function () {
  const projection = {
    fitted: true,
    center_x: 500,
    center_y: 305,
    mid_lat: 10,
    mid_lon: 180,
    cos_lat: 0.984807753012208,
    scale: 1882.0407030641018,
  };
  const fixes = [
    { id: 1, lat: 10, lon: 179.8, segment: 0, svg_x: 999, svg_y: 888 },
    { id: 2, lat: 10, lon: -179.8, segment: 0, svg_x: 111, svg_y: 222 },
  ];
  const projected = core.reprojectFixes(fixes, projection);
  closeTo(projected[0].svg_x, 129.31034482760623, 1e-6);
  closeTo(projected[0].svg_y, 305, 1e-6);
  closeTo(projected[1].svg_x, 870.6896551723937, 1e-6);
  closeTo(projected[1].svg_y, 305, 1e-6);
  assert.equal(fixes[0].svg_x, 999, "input fixes must not be mutated");
  assert.equal(fixes[1].svg_x, 111);

  const changedProjection = Object.assign({}, projection, {
    center_x: 480,
    center_y: 320,
    mid_lat: 10.5,
    mid_lon: 180,
    scale: 900,
  });
  const reprojected = core.reprojectFixes(fixes, changedProjection);
  assert.notEqual(reprojected[0].svg_x, projected[0].svg_x);
  closeTo(reprojected[0].svg_x, 480 + (179.8 - 180) * projection.cos_lat * 900, 1e-6);
  closeTo(reprojected[0].svg_y, 320 - (10 - 10.5) * 900, 1e-6);
  closeTo(reprojected[1].svg_x, 480 + (180.2 - 180) * projection.cos_lat * 900, 1e-6);
});

test("reprojectFixes resets longitude unwrapping at segment boundaries and preserves clone when unfitted", function () {
  const lons = core.unwrapPlotLongitudes([
    { lat: 10, lon: 179.8, segment: 0 },
    { lat: 10, lon: -179.8, segment: 0 },
    { lat: 12, lon: -170, segment: 1 },
    { lat: 12, lon: 175, segment: 1 },
  ]);
  assert.deepEqual(lons, [179.8, 180.2, -170, -185]);
  const original = [{ id: 1, lat: 10, lon: 20, segment: 0, svg_x: 12, svg_y: 34 }];
  const unfitted = core.reprojectFixes(original, { fitted: false });
  assert.notEqual(unfitted, original);
  assert.deepEqual(unfitted, original);
  assert.deepEqual(core.reprojectFixes(null, {}), []);
});

test("pushBoundedCall keeps only the most recent entries", function () {
  const calls = [];
  for (let index = 0; index < 250; index++) {
    core.pushBoundedCall(calls, { type: index % 2 ? "ease" : "jump", center: [index, index] });
  }
  assert.equal(calls.length, core.CALL_HISTORY_LIMIT);
  assert.equal(calls.length, 200);
  assert.equal(calls[0].center[0], 50);
  assert.equal(calls[calls.length - 1].center[0], 249);

  const small = [];
  core.pushBoundedCall(small, { type: "ease" }, 3);
  core.pushBoundedCall(small, { type: "jump" }, 3);
  core.pushBoundedCall(small, { type: "ease" }, 3);
  core.pushBoundedCall(small, { type: "jump" }, 3);
  assert.deepEqual(small.map((entry) => entry.type), ["jump", "ease", "jump"]);
  assert.deepEqual(core.pushBoundedCall(undefined, { type: "ease" }), []);
});
