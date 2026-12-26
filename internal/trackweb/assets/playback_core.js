/* Pure playback/timeline logic shared by the offline HTML viewer and Node tests. */
(function (root, factory) {
  if (typeof module === "object" && module.exports) {
    module.exports = factory();
  } else {
    root.AerolatchPlaybackCore = factory();
  }
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  "use strict";

  const PLAYBACK_SPEEDS = [1, 2, 5, 10, 30];
  const REASON_LABELS = {
    missing_fix: "missing valid fix",
    aircraft_change: "aircraft identity changed",
    long_gap: "recorded interval exceeds twice the recording interval",
    non_positive_interval: "recorded timestamp did not advance",
  };

  function clamp(value, minimum, maximum) {
    const number = Number(value);
    if (!Number.isFinite(number)) return minimum;
    return Math.min(maximum, Math.max(minimum, number));
  }

  function finiteNumber(value) {
    if (value === null || value === undefined) return null;
    const number = Number(value);
    return Number.isFinite(number) ? number : null;
  }

  function reasonLabel(reason) {
    return REASON_LABELS[reason] || String(reason || "discontinuity");
  }

  function formatUTC(timeMs) {
    const number = finiteNumber(timeMs);
    if (number === null) return "unavailable";
    const text = new Date(number).toISOString();
    return text.replace(".000Z", "Z");
  }

  function formatDuration(ms) {
    const number = Math.max(0, Number(ms) || 0);
    if (number < 1000) return Math.round(number) + " ms";
    const totalSeconds = number / 1000;
    if (totalSeconds < 60) return totalSeconds.toFixed(1).replace(/\.0$/, "") + " s";
    const minutes = Math.floor(totalSeconds / 60);
    const seconds = Math.round(totalSeconds % 60);
    return minutes + "m " + seconds + "s";
  }

  function formatLatLon(latitude, longitude) {
    const lat = finiteNumber(latitude);
    const lon = finiteNumber(longitude);
    if (lat === null || lon === null) return "unavailable";
    return lat.toFixed(5) + ", " + lon.toFixed(5);
  }

  function shortestLongitudeDelta(from, to) {
    let delta = ((Number(to) - Number(from) + 540) % 360) - 180;
    if (delta === -180 && Number(to) > Number(from)) delta = 180;
    return delta;
  }

  function interpolateLongitude(from, to, fraction) {
    const f = clamp(fraction, 0, 1);
    const start = Number(from);
    const end = Number(to);
    if (f <= 0) return start;
    if (f >= 1) return end;
    let longitude = start + shortestLongitudeDelta(start, end) * f;
    while (longitude > 180) longitude -= 360;
    while (longitude < -180) longitude += 360;
    return longitude;
  }

  function interpolatePosition(fromFix, toFix, fraction) {
    const f = clamp(fraction, 0, 1);
    return {
      lat: Number(fromFix.lat) + (Number(toFix.lat) - Number(fromFix.lat)) * f,
      lon: interpolateLongitude(fromFix.lon, toFix.lon, f),
      x: Number(fromFix.svg_x) + (Number(toFix.svg_x) - Number(fromFix.svg_x)) * f,
      y: Number(fromFix.svg_y) + (Number(toFix.svg_y) - Number(fromFix.svg_y)) * f,
    };
  }

  function headingState(fix) {
    const degrees = fix ? finiteNumber(fix.heading_deg) : null;
    if (degrees === null) {
      return { deg: null, calculated: false, neutral: true, available: false, text: "unavailable" };
    }
    const calculated = fix.calculated_heading === true;
    return {
      deg: degrees,
      calculated: calculated,
      neutral: false,
      available: true,
      text: (calculated ? "~" : "") + Math.round(degrees) + "°",
    };
  }

  function unavailableInfo() {
    return {
      fix_index: null,
      fix_id: null,
      callsign: "unavailable",
      registration: "unavailable",
      hex: "unavailable",
      aircraft: "unavailable",
      altitude_ft: null,
      altitude_text: "unavailable",
      speed_kt: null,
      calculated_speed: false,
      speed_text: "unavailable",
      heading_deg: null,
      calculated_heading: false,
      heading_neutral: true,
      heading_available: false,
      heading_text: "unavailable",
      position: "unavailable",
      recorded_fix_time_utc: "unavailable",
      recorded_fix_time_ms: null,
      interpolated: false,
      from_fix_id: null,
      to_fix_id: null,
    };
  }

  function formatAltitude(altitudeFeet) {
    const altitude = finiteNumber(altitudeFeet);
    if (altitude === null) return "unavailable";
    return Math.round(altitude) + " ft";
  }

  function formatSpeed(fix) {
    const speed = finiteNumber(fix.speed_kt);
    if (speed === null) return "unavailable";
    return (fix.calculated_speed === true ? "~" : "") + Math.round(speed) + " kt";
  }

  function infoForFix(fix) {
    if (!fix) return unavailableInfo();
    const heading = headingState(fix);
    const altitude = finiteNumber(fix.altitude_ft);
    const speed = finiteNumber(fix.speed_kt);
    return {
      fix_index: fix.index,
      fix_id: fix.id,
      callsign: fix.callsign || "unavailable",
      registration: fix.registration || "unavailable",
      hex: fix.hex || "unavailable",
      aircraft: fix.aircraft || "unavailable",
      altitude_ft: altitude,
      altitude_text: formatAltitude(altitude),
      speed_kt: speed,
      calculated_speed: fix.calculated_speed === true,
      speed_text: formatSpeed(fix),
      heading_deg: heading.deg,
      calculated_heading: heading.calculated,
      heading_neutral: heading.neutral,
      heading_available: heading.available,
      heading_text: heading.text,
      position: formatLatLon(fix.lat, fix.lon),
      recorded_fix_time_utc: fix.time_utc || formatUTC(fix.time_ms),
      recorded_fix_time_ms: finiteNumber(fix.time_ms),
      interpolated: false,
      from_fix_id: fix.id,
      to_fix_id: null,
    };
  }

  function buildTimeline(data) {
    const fixes = Array.isArray(data && data.fixes) ? data.fixes : [];
    const playbackMs = [];
    let elapsed = 0;
    for (let index = 0; index < fixes.length; index++) {
      if (index > 0) {
        const delta = Number(fixes[index].time_ms) - Number(fixes[index - 1].time_ms);
        if (Number.isFinite(delta) && delta > 0) elapsed += delta;
      }
      playbackMs.push(elapsed);
    }
    const durationMs = fixes.length ? playbackMs[playbackMs.length - 1] : 0;
    const rawSegments = Array.isArray(data && data.segments) ? data.segments : [];
    const segments = rawSegments.map(function (segment, position) {
      const startFix = Number(segment.start_fix);
      const endFix = Number(segment.end_fix);
      return {
        index: Number.isInteger(segment.index) ? segment.index : position,
        start_fix: startFix,
        end_fix: endFix,
        start_playback_ms: playbackMs[startFix] || 0,
        end_playback_ms: playbackMs[endFix] || 0,
        continuous: Number.isFinite(startFix) && Number.isFinite(endFix) && endFix > startFix,
      };
    });
    const gaps = (Array.isArray(data && data.gaps) ? data.gaps : []).map(function (gap) {
      const fromFix = Number(gap.after_fix);
      const toFix = Number(gap.before_fix);
      const fromMs = playbackMs[fromFix] || 0;
      const toMs = playbackMs[toFix] || 0;
      const recordedDelta = finiteNumber(gap.recorded_delta_ms);
      const delta = recordedDelta === null ? 0 : recordedDelta;
      return {
        after_fix: fromFix,
        before_fix: toFix,
        reason: String(gap.reason || "discontinuity"),
        recorded_delta_ms: delta,
        from_playback_ms: fromMs,
        to_playback_ms: toMs,
        duration_ms: Math.max(0, toMs - fromMs),
        non_positive_time: delta <= 0 || toMs <= fromMs,
      };
    });
    const segmentForFix = [];
    const continuousForFix = [];
    segments.forEach(function (segment) {
      for (let index = segment.start_fix; index <= segment.end_fix; index++) {
        segmentForFix[index] = segment.index;
        continuousForFix[index] = segment.continuous;
      }
    });
    const gapByAfter = new Map();
    gaps.forEach(function (gap) { gapByAfter.set(gap.after_fix, gap); });
    return {
      fixes: fixes,
      playback_ms: playbackMs,
      duration_ms: durationMs,
      segments: segments,
      gaps: gaps,
      segment_for_fix: segmentForFix,
      continuous_for_fix: continuousForFix,
      gap_by_after: gapByAfter,
    };
  }

  function upperBound(values, target) {
    let low = 0;
    let high = values.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (values[middle] <= target) low = middle + 1;
      else high = middle;
    }
    return low;
  }

  function lowerBound(values, target) {
    let low = 0;
    let high = values.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (values[middle] < target) low = middle + 1;
      else high = middle;
    }
    return low;
  }

  function lastFixPlaybackMs(timeline, timeMs) {
    if (!timeline.playback_ms.length) return 0;
    const target = clamp(timeMs, 0, timeline.duration_ms);
    const upper = upperBound(timeline.playback_ms, target);
    return timeline.playback_ms[Math.max(0, upper - 1)];
  }

  function previousFixTime(data, timeline, currentMs) {
    if (!timeline.playback_ms.length) return 0;
    const target = clamp(currentMs, 0, timeline.duration_ms);
    const before = lowerBound(timeline.playback_ms, target);
    if (before <= 0) return 0;
    return timeline.playback_ms[before - 1];
  }

  function nextFixTime(data, timeline, currentMs) {
    if (!timeline.playback_ms.length) return 0;
    const target = clamp(currentMs, 0, timeline.duration_ms);
    const after = upperBound(timeline.playback_ms, target);
    if (after >= timeline.playback_ms.length) return timeline.duration_ms;
    return timeline.playback_ms[after];
  }

  function makeFixState(fix, index, timeline, options) {
    const position = {
      lat: Number(fix.lat),
      lon: Number(fix.lon),
      x: Number(fix.svg_x),
      y: Number(fix.svg_y),
    };
    const heading = headingState(fix);
    const info = infoForFix(fix);
    const reducedStep = Boolean(options && options.reducedMotion);
    return {
      playhead_ms: options && options.playheadMs !== undefined ? options.playheadMs : timeline.playback_ms[index],
      duration_ms: timeline.duration_ms,
      state: "fix",
      marker_visible: true,
      interpolated: false,
      reduced_motion_step: reducedStep && options && options.betweenFixes === true,
      fix_index: index,
      from_fix_index: index,
      to_fix_index: null,
      fraction: null,
      position: position,
      heading: heading,
      info: info,
      gap: null,
      discontinuity: null,
      recorded_time_ms: finiteNumber(fix.time_ms),
      status_message: reducedStep && options && options.betweenFixes === true
        ? "Reduced motion: showing recorded fix " + fix.id + " until the next recorded fix"
        : "Recorded fix " + fix.id + " at " + info.recorded_fix_time_utc,
    };
  }

  function gapState(fix, index, timeline, options) {
    const gap = options.gap;
    const label = reasonLabel(gap.reason);
    const previousFix = timeline.fixes[gap.after_fix];
    const nextFix = timeline.fixes[gap.before_fix];
    const info = unavailableInfo();
    return {
      playhead_ms: options.playheadMs,
      duration_ms: timeline.duration_ms,
      state: "gap",
      marker_visible: false,
      interpolated: false,
      reduced_motion_step: false,
      fix_index: null,
      from_fix_index: gap.after_fix,
      to_fix_index: gap.before_fix,
      fraction: null,
      position: null,
      heading: { deg: null, calculated: false, neutral: true, available: false, text: "unavailable" },
      info: info,
      gap: gap,
      discontinuity: null,
      recorded_time_ms: null,
      status_message: "No current fix — gap (" + label + ") between fix " + (previousFix ? previousFix.id : "?") +
        " at " + (previousFix ? previousFix.time_utc : "unavailable") + " and fix " +
        (nextFix ? nextFix.id : "?") + " at " + (nextFix ? nextFix.time_utc : "unavailable"),
    };
  }

  function stateAt(data, timeline, playheadMs, options) {
    const opts = options || {};
    const reducedMotion = opts.reducedMotion === true;
    const fixes = timeline.fixes;
    if (!fixes.length) {
      return {
        playhead_ms: 0, duration_ms: 0, state: "gap", marker_visible: false, interpolated: false,
        reduced_motion_step: false, fix_index: null, from_fix_index: null, to_fix_index: null,
        fraction: null, position: null,
        heading: { deg: null, calculated: false, neutral: true, available: false, text: "unavailable" },
        info: unavailableInfo(), gap: null, discontinuity: null, recorded_time_ms: null,
        status_message: "No recorded fixes available",
      };
    }
    const time = clamp(playheadMs, 0, timeline.duration_ms);
    if (time <= 0) {
      const first = makeFixState(fixes[0], 0, timeline, { playheadMs: 0, reducedMotion: false });
      first.playhead_ms = time;
      return first;
    }

    const discontinuities = timeline.gaps.filter(function (gap) {
      return gap.non_positive_time && Math.abs(gap.to_playback_ms - time) < 1e-6;
    });
    if (discontinuities.length) {
      const gap = discontinuities.reduce(function (selected, candidate) {
        return candidate.before_fix >= selected.before_fix ? candidate : selected;
      });
      const fixIndex = gap.before_fix;
      const fix = fixes[fixIndex];
      const fixState = makeFixState(fix, fixIndex, timeline, { playheadMs: time, reducedMotion: reducedMotion });
      fixState.state = "discontinuity";
      fixState.discontinuity = gap;
      fixState.reduced_motion_step = false;
      fixState.status_message = "Discontinuity: " + reasonLabel(gap.reason) +
        "; playback remains monotonic at fix " + fix.id + " (" + fix.time_utc + ")";
      return fixState;
    }

    const exactIndex = upperBound(timeline.playback_ms, time) - 1;
    if (exactIndex >= 0 && Math.abs(timeline.playback_ms[exactIndex] - time) < 1e-6) {
      return makeFixState(fixes[exactIndex], exactIndex, timeline, { playheadMs: time, reducedMotion: reducedMotion });
    }

    const upper = upperBound(timeline.playback_ms, time);
    const lower = upper - 1;
    if (lower < 0) {
      const first = makeFixState(fixes[0], 0, timeline, { playheadMs: time, reducedMotion: reducedMotion });
      first.playhead_ms = time;
      return first;
    }
    if (upper >= fixes.length) {
      return makeFixState(fixes[fixes.length - 1], fixes.length - 1, timeline, { playheadMs: time, reducedMotion: reducedMotion });
    }
    const gap = timeline.gap_by_after.get(lower);
    if (gap && gap.before_fix === upper && gap.duration_ms > 1e-6) {
      return gapState(fixes[lower], lower, timeline, { playheadMs: time, gap: gap });
    }
    const sameSegment = timeline.segment_for_fix[lower] !== undefined &&
      timeline.segment_for_fix[lower] === timeline.segment_for_fix[upper] &&
      upper === lower + 1 &&
      !(gap && gap.before_fix === upper);
    if (!sameSegment) {
      const syntheticGap = gap || {
        after_fix: lower, before_fix: upper, reason: "discontinuity", recorded_delta_ms: 0,
        from_playback_ms: timeline.playback_ms[lower], to_playback_ms: timeline.playback_ms[upper],
        duration_ms: Math.max(0, timeline.playback_ms[upper] - timeline.playback_ms[lower]), non_positive_time: false,
      };
      if (syntheticGap.duration_ms > 1e-6) {
        return gapState(fixes[lower], lower, timeline, { playheadMs: time, gap: syntheticGap });
      }
      const fixState = makeFixState(fixes[upper], upper, timeline, { playheadMs: time, reducedMotion: reducedMotion });
      fixState.state = "discontinuity";
      fixState.discontinuity = syntheticGap;
      fixState.status_message = "Discontinuity: playback remains monotonic at fix " + fixes[upper].id;
      return fixState;
    }
    const fromFix = fixes[lower];
    const toFix = fixes[upper];
    const span = timeline.playback_ms[upper] - timeline.playback_ms[lower];
    const fraction = span > 0 ? clamp((time - timeline.playback_ms[lower]) / span, 0, 1) : 0;
    if (reducedMotion) {
      return makeFixState(fromFix, lower, timeline, { playheadMs: time, reducedMotion: true, betweenFixes: true });
    }
    const position = interpolatePosition(fromFix, toFix, fraction);
    const heading = headingState(fromFix);
    const info = infoForFix(fromFix);
    info.interpolated = true;
    info.position = formatLatLon(position.lat, position.lon);
    info.to_fix_id = toFix.id;
    const recordedTime = Number(fromFix.time_ms) + (Number(toFix.time_ms) - Number(fromFix.time_ms)) * fraction;
    return {
      playhead_ms: time,
      duration_ms: timeline.duration_ms,
      state: "interpolated",
      marker_visible: true,
      interpolated: true,
      reduced_motion_step: false,
      fix_index: null,
      from_fix_index: lower,
      to_fix_index: upper,
      fraction: fraction,
      position: position,
      heading: heading,
      info: info,
      gap: null,
      discontinuity: null,
      recorded_time_ms: Number.isFinite(recordedTime) ? recordedTime : Number(fromFix.time_ms),
      status_message: "Interpolated position between recorded fix " + fromFix.id + " at " + fromFix.time_utc +
        " and recorded fix " + toFix.id + " at " + toFix.time_utc,
    };
  }

  function initialPlayerState() {
    return { playing: false, playhead_ms: 0, speed: 1, route_mode: "progressive", follow: false };
  }

  function normalizePlayerState(state) {
    const current = Object.assign(initialPlayerState(), state || {});
    current.playing = current.playing === true;
    current.playhead_ms = Math.max(0, Number(current.playhead_ms) || 0);
    if (PLAYBACK_SPEEDS.indexOf(Number(current.speed)) < 0) current.speed = 1;
    else current.speed = Number(current.speed);
    if (current.route_mode !== "complete") current.route_mode = "progressive";
    current.follow = current.follow === true;
    return current;
  }

  function playerTransition(state, action, timeline) {
    const current = normalizePlayerState(state);
    const duration = timeline ? Math.max(0, Number(timeline.duration_ms) || 0) : 0;
    current.playhead_ms = clamp(current.playhead_ms, 0, duration);
    const type = action && action.type;
    switch (type) {
      case "play":
        if (duration > 0) {
          if (current.playhead_ms >= duration) current.playhead_ms = 0;
          current.playing = true;
        } else {
          current.playing = false;
        }
        break;
      case "pause":
        current.playing = false;
        break;
      case "restart":
        current.playing = false;
        current.playhead_ms = 0;
        break;
      case "scrub":
        current.playing = false;
        current.playhead_ms = clamp(action.time_ms, 0, duration);
        break;
      case "set_speed": {
        const speed = Number(action.speed);
        if (PLAYBACK_SPEEDS.indexOf(speed) >= 0) current.speed = speed;
        break;
      }
      case "set_route_mode":
        if (action.mode === "complete" || action.mode === "progressive") current.route_mode = action.mode;
        break;
      case "set_follow":
        current.follow = action.follow === true;
        break;
      case "previous_fix":
        current.playing = false;
        current.playhead_ms = previousFixTime(null, timeline, current.playhead_ms);
        break;
      case "next_fix":
        current.playing = false;
        current.playhead_ms = nextFixTime(null, timeline, current.playhead_ms);
        break;
      case "tick":
        if (!current.playing) break;
        {
          const wallDelta = Math.max(0, Number(action.wall_delta_ms) || 0);
          const next = current.playhead_ms + wallDelta * current.speed;
          if (next >= duration) {
            current.playhead_ms = duration;
            current.playing = false;
          } else {
            current.playhead_ms = next;
          }
        }
        break;
      default:
        break;
    }
    return current;
  }

  function routeModeState(data, timeline, playheadMs, mode, options) {
    const selectedMode = mode === "complete" ? "complete" : "progressive";
    const time = clamp(playheadMs, 0, timeline.duration_ms);
    if (selectedMode === "complete") {
      return {
        mode: "complete",
        completed_segments: timeline.segments.length,
        active_segment_index: -1,
        active_fraction: 0,
        playhead_ms: time,
      };
    }
    const effectiveTime = options && options.reducedMotion ? lastFixPlaybackMs(timeline, time) : time;
    const segments = timeline.segments;
    let low = 0;
    let high = segments.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (segments[middle].end_playback_ms <= effectiveTime) low = middle + 1;
      else high = middle;
    }
    const completed = low;
    let activeIndex = -1;
    let activeFraction = 0;
    if (completed < segments.length) {
      const candidate = segments[completed];
      if (candidate.start_playback_ms <= effectiveTime && candidate.end_playback_ms > effectiveTime) {
        activeIndex = candidate.index;
        const span = candidate.end_playback_ms - candidate.start_playback_ms;
        activeFraction = span > 0 ? clamp((effectiveTime - candidate.start_playback_ms) / span, 0, 1) : 0;
      }
    }
    return {
      mode: "progressive",
      completed_segments: completed,
      active_segment_index: activeIndex,
      active_fraction: activeFraction,
      playhead_ms: time,
    };
  }

  return {
    PLAYBACK_SPEEDS: PLAYBACK_SPEEDS,
    clamp: clamp,
    formatUTC: formatUTC,
    formatDuration: formatDuration,
    formatLatLon: formatLatLon,
    shortestLongitudeDelta: shortestLongitudeDelta,
    interpolateLongitude: interpolateLongitude,
    interpolatePosition: interpolatePosition,
    headingState: headingState,
    infoForFix: infoForFix,
    unavailableInfo: unavailableInfo,
    buildTimeline: buildTimeline,
    stateAt: stateAt,
    initialPlayerState: initialPlayerState,
    normalizePlayerState: normalizePlayerState,
    playerTransition: playerTransition,
    routeModeState: routeModeState,
    previousFixTime: previousFixTime,
    nextFixTime: nextFixTime,
    lastFixPlaybackMs: lastFixPlaybackMs,
    reasonLabel: reasonLabel,
  };
});
