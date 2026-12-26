/* Pure live playback projection, freshness and bounded-call helpers shared by the live UI and Node tests. */
(function (root, factory) {
  if (typeof module === "object" && module.exports) {
    module.exports = factory();
  } else {
    root.AerolatchLiveCore = factory();
  }
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  "use strict";

  const CALL_HISTORY_LIMIT = 200;

  function formatAge(ms) {
    if (ms === null || ms === undefined) return "unavailable";
    const number = Number(ms);
    if (!Number.isFinite(number) || number < 0) return "unavailable";
    const seconds = Math.floor(number / 1000);
    if (seconds < 1) return "<1 s";
    if (seconds < 60) return seconds + " s";
    const minutes = Math.floor(seconds / 60);
    return minutes + "m " + (seconds % 60) + "s";
  }

  function formatOnGround(value) {
    if (value === true) return "on ground";
    if (value === false) return "airborne";
    return "unavailable";
  }

  function unwrapPlotLongitudes(fixes) {
    const plotLons = [];
    let previousPlotLon = 0;
    let previousSegment = null;
    for (let index = 0; index < fixes.length; index++) {
      const fix = fixes[index];
      const segment = fix.segment === undefined || fix.segment === null ? null : Number(fix.segment);
      let plotLon = Number(fix.lon);
      if (index > 0 && segment !== null && previousSegment !== null && segment === previousSegment) {
        while (plotLon - previousPlotLon > 180) plotLon -= 360;
        while (previousPlotLon - plotLon > 180) plotLon += 360;
      }
      previousSegment = segment;
      previousPlotLon = plotLon;
      plotLons.push(plotLon);
    }
    return plotLons;
  }

  function reprojectFixes(fixes, projection, segments) {
    if (!Array.isArray(fixes)) return [];
    const projected = fixes.map(function (fix) { return Object.assign({}, fix); });
    if (Array.isArray(segments)) {
      segments.forEach(function (segment) {
        const start = Number(segment.start_fix);
        const end = Number(segment.end_fix);
        const index = Number(segment.index);
        if (!Number.isFinite(start) || !Number.isFinite(end) || !Number.isFinite(index)) return;
        for (let position = Math.max(0, start); position <= end && position < projected.length; position++) {
          projected[position].segment = index;
        }
      });
    }
    if (projected.length === 0 || !projection || projection.fitted !== true) return projected;
    const centerX = Number(projection.center_x);
    const centerY = Number(projection.center_y);
    const midLat = Number(projection.mid_lat);
    const midLon = Number(projection.mid_lon);
    const cosLat = Number(projection.cos_lat);
    const scale = Number(projection.scale);
    if (!Number.isFinite(centerX) || !Number.isFinite(centerY) || !Number.isFinite(midLat) ||
        !Number.isFinite(midLon) || !Number.isFinite(cosLat) || !Number.isFinite(scale)) {
      return projected;
    }
    const plotLons = unwrapPlotLongitudes(projected);
    for (let index = 0; index < projected.length; index++) {
      const lat = Number(projected[index].lat);
      const plotLon = plotLons[index];
      if (!Number.isFinite(lat) || !Number.isFinite(plotLon)) continue;
      projected[index].svg_x = centerX + (plotLon - midLon) * cosLat * scale;
      projected[index].svg_y = centerY - (lat - midLat) * scale;
    }
    return projected;
  }

  function effectiveLastFix(state) {
    const unavailable = { time_utc: "unavailable", time_ms: null };
    if (!state || typeof state !== "object" || state.awaiting_first_snapshot === true) return unavailable;
    const telemetry = state.telemetry || {};
    if (telemetry.has_current_fix === true &&
        telemetry.fix_time_ms !== null && telemetry.fix_time_ms !== undefined) {
      return {
        time_utc: telemetry.fix_time_utc || "unavailable",
        time_ms: Number(telemetry.fix_time_ms),
      };
    }
    const fixes = Array.isArray(state.fixes) ? state.fixes : [];
    if (fixes.length > 0) {
      const last = fixes[fixes.length - 1];
      const timeMs = last.time_ms === null || last.time_ms === undefined ? null : Number(last.time_ms);
      return {
        time_utc: last.time_utc || "unavailable",
        time_ms: Number.isFinite(timeMs) ? timeMs : null,
      };
    }
    if (telemetry.last_recorded_fix_time_ms !== null && telemetry.last_recorded_fix_time_ms !== undefined) {
      const timeMs = Number(telemetry.last_recorded_fix_time_ms);
      if (Number.isFinite(timeMs)) {
        return {
          time_utc: telemetry.last_recorded_fix_time_utc || "unavailable",
          time_ms: timeMs,
        };
      }
    }
    if (telemetry.fix_time_ms !== null && telemetry.fix_time_ms !== undefined) {
      const timeMs = Number(telemetry.fix_time_ms);
      if (Number.isFinite(timeMs)) {
        return {
          time_utc: telemetry.fix_time_utc || "unavailable",
          time_ms: timeMs,
        };
      }
    }
    return unavailable;
  }

  function pushBoundedCall(calls, entry, limit) {
    if (!Array.isArray(calls)) return [];
    const maximum = Number.isFinite(Number(limit)) && Number(limit) > 0
      ? Math.floor(Number(limit))
      : CALL_HISTORY_LIMIT;
    calls.push(entry);
    if (calls.length > maximum) {
      calls.splice(0, calls.length - maximum);
    }
    return calls;
  }

  return {
    CALL_HISTORY_LIMIT: CALL_HISTORY_LIMIT,
    formatAge: formatAge,
    formatOnGround: formatOnGround,
    unwrapPlotLongitudes: unwrapPlotLongitudes,
    reprojectFixes: reprojectFixes,
    effectiveLastFix: effectiveLastFix,
    pushBoundedCall: pushBoundedCall,
  };
});
