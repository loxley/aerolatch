"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
const core = require(path.join(__dirname, "..", "internal", "trackweb", "assets", "playback_core.js"));

function utc(ms) {
  return new Date(ms).toISOString().replace(".000Z", "Z");
}

function fix(id, timeMs, lat, lon, segment, extra) {
  const options = extra || {};
  const index = id - 1;
  return Object.assign({
    id: id,
    index: index,
    segment: segment,
    time_ms: timeMs,
    time_utc: utc(timeMs),
    lat: lat,
    lon: lon,
    svg_x: 100 + index * 20,
    svg_y: 100 + index * 10,
    altitude_ft: 8000 + index * 100,
    speed_kt: 400 + index,
    calculated_speed: false,
    heading_deg: 90,
    calculated_heading: false,
    callsign: "CALL" + id,
    registration: "REG" + id,
    hex: "abc00" + id,
    aircraft: "abc00" + id + " · CALL" + id,
    position: lat.toFixed(5) + ", " + lon.toFixed(5),
    altitude: (8000 + index * 100) + " ft",
    speed: (400 + index) + " kt",
    heading: "90°",
    title: "Fix " + id,
  }, options);
}

function sampleData(fixes, segments, gaps) {
  return {
    schema: "aerolatch.track-playback/v1",
    fixes: fixes,
    segments: segments || [],
    gaps: gaps || [],
  };
}

test("timeline consumes positive gaps, remains monotonic on non-positive timestamps, and blocks interpolation across gaps", function () {
  const data = sampleData(
    [
      fix(1, 1000, 10, 20, 0, { heading_deg: 10 }),
      fix(2, 6000, 11, 21, 0, { heading_deg: 20 }),
      fix(3, 16000, 12, 22, 1, { heading_deg: 30 }),
      fix(4, 16000, 12.5, 22.5, 2, { heading_deg: 40 }),
      fix(5, 21000, 13, 23, 2, { heading_deg: 50 }),
    ],
    [
      { index: 0, start_fix: 0, end_fix: 1 },
      { index: 1, start_fix: 2, end_fix: 2 },
      { index: 2, start_fix: 3, end_fix: 4 },
    ],
    [
      { after_fix: 1, before_fix: 2, reason: "missing_fix", recorded_delta_ms: 10000 },
      { after_fix: 2, before_fix: 3, reason: "non_positive_interval", recorded_delta_ms: 0 },
    ]
  );
  const timeline = core.buildTimeline(data);
  assert.deepEqual(timeline.playback_ms, [0, 5000, 15000, 15000, 20000]);
  assert.equal(timeline.duration_ms, 20000);
  assert.equal(timeline.gaps[0].duration_ms, 10000);
  assert.equal(timeline.gaps[1].duration_ms, 0);
  assert.equal(timeline.gaps[1].non_positive_time, true);

  const start = core.stateAt(data, timeline, 0);
  assert.equal(start.state, "fix");
  assert.equal(start.fix_index, 0);
  assert.equal(start.position.lat, 10);
  assert.equal(start.info.recorded_fix_time_utc, utc(1000));
  assert.equal(start.marker_visible, true);

  const middle = core.stateAt(data, timeline, 2500);
  assert.equal(middle.state, "interpolated");
  assert.equal(middle.interpolated, true);
  assert.equal(middle.fraction, 0.5);
  assert.equal(middle.position.lat, 10.5);
  assert.equal(middle.position.lon, 20.5);
  assert.equal(middle.heading.deg, 10);
  assert.equal(middle.info.callsign, "CALL1");
  assert.equal(middle.info.position, "10.50000, 20.50000");
  assert.match(middle.status_message, /Interpolated position between recorded fix 1/);

  const gap = core.stateAt(data, timeline, 10000);
  assert.equal(gap.state, "gap");
  assert.equal(gap.marker_visible, false);
  assert.equal(gap.position, null);
  assert.equal(gap.info.callsign, "unavailable");
  assert.equal(gap.info.heading_neutral, true);
  assert.equal(gap.gap.reason, "missing_fix");
  assert.match(gap.status_message, /No current fix — gap \(missing valid fix\)/);

  const discontinuity = core.stateAt(data, timeline, 15000);
  assert.equal(discontinuity.state, "discontinuity");
  assert.equal(discontinuity.marker_visible, true);
  assert.equal(discontinuity.fix_index, 3);
  assert.equal(discontinuity.discontinuity.reason, "non_positive_interval");
  assert.match(discontinuity.status_message, /playback remains monotonic/);

  const afterDiscontinuity = core.stateAt(data, timeline, 17500);
  assert.equal(afterDiscontinuity.state, "interpolated");
  assert.equal(afterDiscontinuity.from_fix_index, 3);
  assert.equal(afterDiscontinuity.to_fix_index, 4);
  assert.equal(afterDiscontinuity.fraction, 0.5);
  assert.equal(afterDiscontinuity.position.lat, 12.75);
});

test("antimeridian interpolation uses the shortest longitude arc and preserves endpoints", function () {
  assert.ok(Math.abs(core.shortestLongitudeDelta(179.8, -179.8) - 0.4) < 1e-9);
  assert.ok(Math.abs(core.interpolateLongitude(179.8, -179.8, 0.25) - 179.9) < 1e-9);
  assert.ok(core.interpolateLongitude(179.8, -179.8, 0.5) >= 179.999999);
  assert.ok(Math.abs(core.interpolateLongitude(179.8, -179.8, 0.75) - -179.9) < 1e-9);
  assert.equal(core.interpolateLongitude(179.8, -179.8, 0), 179.8);
  assert.equal(core.interpolateLongitude(179.8, -179.8, 1), -179.8);

  const data = sampleData(
    [
      fix(1, 0, 10, 179.8, 0),
      fix(2, 10000, 10, -179.8, 0),
    ],
    [{ index: 0, start_fix: 0, end_fix: 1 }],
    []
  );
  const timeline = core.buildTimeline(data);
  const mid = core.stateAt(data, timeline, 5000);
  assert.equal(mid.state, "interpolated");
  assert.equal(mid.position.lat, 10);
  assert.ok(Math.abs(mid.position.lon) >= 179.999999);
});

test("heading and aircraft info prefer reported values, mark calculated values, and use neutral unavailable state", function () {
  const reported = core.headingState({ heading_deg: 42, calculated_heading: false });
  assert.deepEqual(reported, { deg: 42, calculated: false, neutral: false, available: true, text: "42°" });
  const calculated = core.headingState({ heading_deg: 42, calculated_heading: true });
  assert.equal(calculated.text, "~42°");
  assert.equal(calculated.calculated, true);
  const missing = core.headingState({ heading_deg: null, calculated_heading: true });
  assert.deepEqual(missing, { deg: null, calculated: false, neutral: true, available: false, text: "unavailable" });

  const data = sampleData(
    [
      fix(1, 0, 10, 20, 0, {
        callsign: "",
        altitude_ft: null,
        speed_kt: 410.4,
        calculated_speed: true,
        heading_deg: 45,
        calculated_heading: true,
      }),
    ],
    [{ index: 0, start_fix: 0, end_fix: 0 }],
    []
  );
  const timeline = core.buildTimeline(data);
  const state = core.stateAt(data, timeline, 0);
  assert.equal(state.heading.deg, 45);
  assert.equal(state.heading.calculated, true);
  assert.equal(state.heading.neutral, false);
  assert.equal(state.info.callsign, "unavailable");
  assert.equal(state.info.altitude_text, "unavailable");
  assert.equal(state.info.speed_text, "~410 kt");
  assert.equal(state.info.calculated_speed, true);
  assert.equal(state.info.heading_text, "~45°");
  assert.equal(state.info.recorded_fix_time_utc, utc(0));
});

test("playback transitions cover speed mapping, pause, restart, scrubbing auto-pause, and fix stepping", function () {
  const data = sampleData(
    [
      fix(1, 0, 0, 0, 0),
      fix(2, 10000, 1, 1, 0),
      fix(3, 30000, 2, 2, 1),
    ],
    [
      { index: 0, start_fix: 0, end_fix: 1 },
      { index: 1, start_fix: 2, end_fix: 2 },
    ],
    [{ after_fix: 1, before_fix: 2, reason: "long_gap", recorded_delta_ms: 20000 }]
  );
  const timeline = core.buildTimeline(data);
  assert.equal(timeline.duration_ms, 30000);
  let state = core.initialPlayerState();
  assert.deepEqual(state, { playing: false, playhead_ms: 0, speed: 1, route_mode: "progressive", follow: false });

  state = core.playerTransition(state, { type: "play" }, timeline);
  assert.equal(state.playing, true);
  assert.equal(state.playhead_ms, 0);
  for (const speed of core.PLAYBACK_SPEEDS) {
    let probe = core.playerTransition(state, { type: "set_speed", speed: speed }, timeline);
    probe = core.playerTransition(Object.assign({}, probe, { playhead_ms: 0 }), { type: "tick", wall_delta_ms: 100 }, timeline);
    assert.equal(probe.playhead_ms, 100 * speed);
    assert.equal(probe.playing, true);
  }
  let ticked = core.playerTransition(Object.assign({}, state, { speed: 2 }), { type: "tick", wall_delta_ms: 1000 }, timeline);
  assert.equal(ticked.playhead_ms, 2000);
  ticked = core.playerTransition(ticked, { type: "pause" }, timeline);
  assert.equal(ticked.playing, false);
  assert.equal(ticked.playhead_ms, 2000);
  ticked = core.playerTransition(ticked, { type: "tick", wall_delta_ms: 1000 }, timeline);
  assert.equal(ticked.playhead_ms, 2000);

  const scrubbed = core.playerTransition(Object.assign({}, state, { playing: true }), { type: "scrub", time_ms: 15000 }, timeline);
  assert.equal(scrubbed.playing, false);
  assert.equal(scrubbed.playhead_ms, 15000);
  assert.equal(core.playerTransition(scrubbed, { type: "scrub", time_ms: -50 }, timeline).playhead_ms, 0);
  assert.equal(core.playerTransition(scrubbed, { type: "scrub", time_ms: 999999 }, timeline).playhead_ms, 30000);

  const restarted = core.playerTransition(Object.assign({}, state, { playhead_ms: 12000 }), { type: "restart" }, timeline);
  assert.equal(restarted.playing, false);
  assert.equal(restarted.playhead_ms, 0);

  const previous = core.playerTransition(Object.assign({}, state, { playhead_ms: 15000 }), { type: "previous_fix" }, timeline);
  assert.equal(previous.playing, false);
  assert.equal(previous.playhead_ms, 10000);
  const next = core.playerTransition(previous, { type: "next_fix" }, timeline);
  assert.equal(next.playhead_ms, 30000);
  assert.equal(core.previousFixTime(null, timeline, 10000), 0);
  assert.equal(core.nextFixTime(null, timeline, 10000), 30000);
  assert.equal(core.previousFixTime(null, timeline, 0), 0);
  assert.equal(core.nextFixTime(null, timeline, 30000), 30000);

  const atEnd = core.playerTransition(Object.assign({}, state, { playhead_ms: 30000 }), { type: "tick", wall_delta_ms: 1 }, timeline);
  assert.equal(atEnd.playing, false);
  const replayed = core.playerTransition(Object.assign({}, state, { playhead_ms: 30000 }), { type: "play" }, timeline);
  assert.equal(replayed.playing, true);
  assert.equal(replayed.playhead_ms, 0);
  const ignoredSpeed = core.playerTransition(state, { type: "set_speed", speed: 3 }, timeline);
  assert.equal(ignoredSpeed.speed, 1);
  assert.equal(core.playerTransition(state, { type: "set_route_mode", mode: "complete" }, timeline).route_mode, "complete");
  assert.equal(core.playerTransition(state, { type: "set_follow", follow: true }, timeline).follow, true);
});

test("reduced motion steps the marker at recorded fixes while preserving gaps and discontinuities", function () {
  const data = sampleData(
    [
      fix(1, 0, 10, 20, 0),
      fix(2, 10000, 20, 30, 0),
      fix(3, 20000, 30, 40, 1),
      fix(4, 20000, 31, 41, 2),
    ],
    [
      { index: 0, start_fix: 0, end_fix: 1 },
      { index: 1, start_fix: 2, end_fix: 2 },
      { index: 2, start_fix: 3, end_fix: 3 },
    ],
    [
      { after_fix: 1, before_fix: 2, reason: "long_gap", recorded_delta_ms: 10000 },
      { after_fix: 2, before_fix: 3, reason: "non_positive_interval", recorded_delta_ms: 0 },
    ]
  );
  const timeline = core.buildTimeline(data);
  const normal = core.stateAt(data, timeline, 5000);
  assert.equal(normal.state, "interpolated");
  assert.equal(normal.position.lat, 15);

  const reduced = core.stateAt(data, timeline, 5000, { reducedMotion: true });
  assert.equal(reduced.state, "fix");
  assert.equal(reduced.interpolated, false);
  assert.equal(reduced.reduced_motion_step, true);
  assert.equal(reduced.fix_index, 0);
  assert.equal(reduced.position.lat, 10);
  assert.match(reduced.status_message, /Reduced motion: showing recorded fix 1/);

  const gap = core.stateAt(data, timeline, 15000, { reducedMotion: true });
  assert.equal(gap.state, "gap");
  assert.equal(gap.marker_visible, false);

  const discontinuity = core.stateAt(data, timeline, 20000, { reducedMotion: true });
  assert.equal(discontinuity.state, "discontinuity");
  assert.equal(discontinuity.fix_index, 3);

  const routeNormal = core.routeModeState(data, timeline, 5000, "progressive");
  assert.equal(routeNormal.completed_segments, 0);
  assert.equal(routeNormal.active_segment_index, 0);
  assert.equal(routeNormal.active_fraction, 0.5);
  const routeReduced = core.routeModeState(data, timeline, 5000, "progressive", { reducedMotion: true });
  assert.equal(routeReduced.completed_segments, 0);
  assert.equal(routeReduced.active_segment_index, 0);
  assert.equal(routeReduced.active_fraction, 0);
});

test("route mode state distinguishes progressive trail from complete recorded route", function () {
  const data = sampleData(
    [
      fix(1, 0, 0, 0, 0),
      fix(2, 10000, 1, 1, 0),
      fix(3, 20000, 2, 2, 1),
      fix(4, 30000, 3, 3, 1),
      fix(5, 40000, 4, 4, 2),
    ],
    [
      { index: 0, start_fix: 0, end_fix: 1 },
      { index: 1, start_fix: 2, end_fix: 3 },
      { index: 2, start_fix: 4, end_fix: 4 },
    ],
    [
      { after_fix: 1, before_fix: 2, reason: "long_gap", recorded_delta_ms: 10000 },
      { after_fix: 3, before_fix: 4, reason: "missing_fix", recorded_delta_ms: 10000 },
    ]
  );
  const timeline = core.buildTimeline(data);
  const first = core.routeModeState(data, timeline, 0, "progressive");
  assert.equal(first.mode, "progressive");
  assert.equal(first.completed_segments, 0);
  assert.equal(first.active_segment_index, 0);
  assert.equal(first.active_fraction, 0);
  const midway = core.routeModeState(data, timeline, 5000, "progressive");
  assert.equal(midway.active_segment_index, 0);
  assert.equal(midway.active_fraction, 0.5);
  const gap = core.routeModeState(data, timeline, 15000, "progressive");
  assert.equal(gap.completed_segments, 1);
  assert.equal(gap.active_segment_index, -1);
  const complete = core.routeModeState(data, timeline, 5000, "complete");
  assert.equal(complete.mode, "complete");
  assert.equal(complete.completed_segments, 3);
  assert.equal(complete.active_segment_index, -1);
});

test("timeline helpers handle empty and single-fix recordings", function () {
  const empty = core.buildTimeline(sampleData([], [], []));
  assert.equal(empty.duration_ms, 0);
  const emptyState = core.stateAt(sampleData([], [], []), empty, 0);
  assert.equal(emptyState.state, "gap");
  assert.equal(emptyState.marker_visible, false);

  const singleData = sampleData([fix(1, 1000, 10, 20, 0)], [{ index: 0, start_fix: 0, end_fix: 0 }], []);
  const single = core.buildTimeline(singleData);
  assert.equal(single.duration_ms, 0);
  const singleState = core.stateAt(singleData, single, 0);
  assert.equal(singleState.state, "fix");
  assert.equal(singleState.fix_index, 0);
  assert.equal(core.routeModeState(singleData, single, 0, "progressive").completed_segments, 1);
  assert.equal(core.formatDuration(0), "0 ms");
  assert.equal(core.formatDuration(1500), "1.5 s");
  assert.equal(core.formatDuration(65000), "1m 5s");
  assert.equal(core.formatUTC(null), "unavailable");
});

test("non-positive first timestamp delta produces discontinuity state at playback time zero", function () {
  const data = sampleData(
    [
      fix(1, 1000, 10, 20, 0),
      fix(2, 500, 11, 21, 1),
      fix(3, 2500, 12, 22, 1),
    ],
    [
      { index: 0, start_fix: 0, end_fix: 0 },
      { index: 1, start_fix: 1, end_fix: 2 },
    ],
    [
      { after_fix: 0, before_fix: 1, reason: "non_positive_interval", recorded_delta_ms: -500 },
    ]
  );
  const timeline = core.buildTimeline(data);
  assert.deepEqual(timeline.playback_ms, [0, 0, 2000]);
  assert.equal(timeline.duration_ms, 2000);
  assert.equal(timeline.gaps[0].duration_ms, 0);
  assert.equal(timeline.gaps[0].non_positive_time, true);

  const start = core.stateAt(data, timeline, 0);
  assert.equal(start.state, "discontinuity");
  assert.equal(start.fix_index, 1);
  assert.equal(start.position.lat, 11);
  assert.equal(start.marker_visible, true);
  assert.equal(start.discontinuity.reason, "non_positive_interval");
  assert.match(start.status_message, /playback remains monotonic/);

  const after = core.stateAt(data, timeline, 1000);
  assert.equal(after.state, "interpolated");
  assert.equal(after.from_fix_index, 1);
  assert.equal(after.to_fix_index, 2);
  assert.equal(after.fraction, 0.5);
  assert.equal(after.position.lat, 11.5);

  const end = core.stateAt(data, timeline, 2000);
  assert.equal(end.state, "fix");
  assert.equal(end.fix_index, 2);
});
