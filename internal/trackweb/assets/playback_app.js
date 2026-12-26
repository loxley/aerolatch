(function () {
  "use strict";
  const dataNode = document.getElementById("track-playback-data");
  const core = window.AerolatchPlaybackCore;
  if (!dataNode || !core) return;
  let data;
  try {
    data = JSON.parse(dataNode.textContent || "{}");
  } catch (error) {
    return;
  }
  const timeline = core.buildTimeline(data);
  let playerState = core.initialPlayerState();
  const reduceQuery = typeof window.matchMedia === "function"
    ? window.matchMedia("(prefers-reduced-motion: reduce)")
    : { matches: false, addEventListener: null, addListener: null };
  let reducedMotion = Boolean(reduceQuery.matches);
  let currentSnapshot = core.stateAt(data, timeline, 0, { reducedMotion: reducedMotion });
  let currentRoute = core.routeModeState(data, timeline, 0, playerState.route_mode, { reducedMotion: reducedMotion });
  const listeners = [];
  let mapReady = false;
  let animationFrame = null;
  let lastFrameTime = null;

  function byId(id) { return document.getElementById(id); }
  function setText(id, value) {
    const node = byId(id);
    if (node) node.textContent = value === null || value === undefined || value === "" ? "unavailable" : String(value);
  }
  function setHidden(id, hidden) {
    const node = byId(id);
    if (node) node.hidden = Boolean(hidden);
  }
  function toggleClass(node, name, enabled) {
    if (!node) return;
    if (node.classList) node.classList.toggle(name, Boolean(enabled));
  }
  function isInteractiveShortcutTarget(target) {
    let node = target;
    if (node && node.nodeType !== 1) node = node.parentElement;
    if (!node) return false;
    if (node.isContentEditable) return true;
    const tagName = String(node.tagName || "").toUpperCase();
    if (/^(INPUT|TEXTAREA|SELECT|BUTTON|SUMMARY|A|AREA)$/.test(tagName)) return true;
    const role = String((node.getAttribute && node.getAttribute("role")) || "").toLowerCase();
    if (/^(button|link|slider|combobox|checkbox|radio|switch|textbox|searchbox|menuitem|option|tab)$/.test(role)) return true;
    if (typeof node.closest === "function") {
      return Boolean(node.closest("a[href], button, summary, input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role], [tabindex]:not([tabindex=\"-1\"])"));
    }
    return false;
  }

  const playButton = byId("playback-play");
  const pauseButton = byId("playback-pause");
  const restartButton = byId("playback-restart");
  const timelineInput = byId("playback-timeline");
  const speedSelect = byId("playback-speed");
  const routeSelect = byId("playback-route-mode");
  const followCheckbox = byId("playback-follow");
  const marker = byId("playback-marker");
  const plot = byId("offline-plot");

  function parsePoints(text) {
    const result = [];
    String(text || "").trim().split(/\s+/).forEach(function (pair) {
      const parts = pair.split(",");
      if (parts.length !== 2) return;
      const x = Number(parts[0]);
      const y = Number(parts[1]);
      if (Number.isFinite(x) && Number.isFinite(y)) result.push([x, y]);
    });
    return result;
  }
  function polylineLength(points) {
    let total = 0;
    for (let index = 1; index < points.length; index++) {
      total += Math.hypot(points[index][0] - points[index - 1][0], points[index][1] - points[index - 1][1]);
    }
    return total;
  }
  const segmentEntries = [];
  const segmentByIndex = new Map();
  if (plot) {
    plot.querySelectorAll("polyline.track-line[data-segment]").forEach(function (node) {
      const index = Number(node.getAttribute("data-segment"));
      const length = polylineLength(parsePoints(node.getAttribute("points")));
      const entry = { index: index, node: node, length: length };
      segmentEntries.push(entry);
      if (Number.isFinite(index)) segmentByIndex.set(index, entry);
    });
  }

  function applyRouteVisibility(route) {
    segmentEntries.forEach(function (entry) {
      const visible = route.mode === "complete" || entry.index < route.completed_segments ||
        entry.index === route.active_segment_index;
      entry.node.style.visibility = visible ? "visible" : "hidden";
      if (!visible || route.mode === "complete" || entry.index < route.completed_segments) {
        entry.node.style.strokeDasharray = "";
        entry.node.style.strokeDashoffset = "";
      }
    });
    if (route.mode === "progressive" && route.active_segment_index >= 0) {
      const active = segmentByIndex.get(route.active_segment_index);
      if (active && active.length > 0) {
        active.node.style.visibility = "visible";
        active.node.style.strokeDasharray = String(active.length);
        active.node.style.strokeDashoffset = String(active.length * (1 - core.clamp(route.active_fraction, 0, 1)));
      }
    }
  }

  let appliedRouteMode = null;
  let appliedCompletedSegments = -1;
  let appliedActiveSegment = -1;
  function updateRoute(route) {
    if (route.mode === "complete") {
      if (appliedRouteMode === "complete") return;
      applyRouteVisibility(route);
      appliedRouteMode = "complete";
      appliedCompletedSegments = route.completed_segments;
      appliedActiveSegment = -1;
      return;
    }
    if (appliedRouteMode !== "progressive" || appliedCompletedSegments !== route.completed_segments ||
        appliedActiveSegment !== route.active_segment_index) {
      applyRouteVisibility(route);
      appliedRouteMode = "progressive";
      appliedCompletedSegments = route.completed_segments;
      appliedActiveSegment = route.active_segment_index;
      return;
    }
    if (route.active_segment_index >= 0) {
      const active = segmentByIndex.get(route.active_segment_index);
      if (active && active.length > 0) {
        active.node.style.strokeDashoffset = String(active.length * (1 - core.clamp(route.active_fraction, 0, 1)));
      }
    }
  }

  function updatePlaybackUi(snapshot, route) {
    const duration = timeline.duration_ms;
    if (timelineInput) {
      timelineInput.max = String(Math.max(0, duration));
      timelineInput.value = String(Math.round(playerState.playhead_ms));
      timelineInput.setAttribute("aria-valuetext",
        core.formatDuration(playerState.playhead_ms) + " of " + core.formatDuration(duration));
    }
    if (speedSelect) speedSelect.value = String(playerState.speed);
    if (routeSelect) routeSelect.value = playerState.route_mode;
    if (followCheckbox) followCheckbox.checked = playerState.follow;
    if (playButton) {
      playButton.disabled = playerState.playing || duration <= 0;
      playButton.setAttribute("aria-pressed", playerState.playing ? "true" : "false");
    }
    if (pauseButton) {
      pauseButton.disabled = !playerState.playing;
      pauseButton.setAttribute("aria-pressed", playerState.playing ? "true" : "false");
    }
    if (restartButton) restartButton.disabled = duration <= 0;
    setText("playback-status", (playerState.playing ? "Playing" : "Paused") + " — " + snapshot.status_message);
    let timelineTimeLabel = "playback/display time (UTC)";
    if (snapshot.state === "interpolated") {
      timelineTimeLabel = "playback/display time (UTC, interpolated)";
    } else if (snapshot.state === "fix" || snapshot.state === "discontinuity") {
      timelineTimeLabel = "recorded fix time (UTC)";
    }
    setText("playback-time", "Playback " + core.formatDuration(playerState.playhead_ms) + " / " +
      core.formatDuration(duration) + " · " + timelineTimeLabel + " " +
      (snapshot.recorded_time_ms === null ? "unavailable (gap)" : core.formatUTC(snapshot.recorded_time_ms)));
    let positionState = "On recorded fix " + (snapshot.info ? snapshot.info.fix_id : "");
    if (snapshot.state === "interpolated") {
      positionState = "Interpolated between recorded fixes " + (snapshot.from_fix_index + 1) + " and " + (snapshot.to_fix_index + 1);
    } else if (snapshot.state === "gap") {
      positionState = "No current fix — gap";
    } else if (snapshot.state === "discontinuity") {
      positionState = "Discontinuity — playback remains monotonic";
    } else if (snapshot.reduced_motion_step) {
      positionState = "Reduced motion — discrete recorded fix " + snapshot.info.fix_id;
    }
    setText("playback-position-state", positionState);
    setText("playback-aircraft-state", positionState);
    setText("playback-route-status", route.mode === "complete"
      ? "Complete recorded route: all recorded segments are shown."
      : "Progressive trail: route reveals up to the playhead.");
    setText("playback-follow-note", mapReady
      ? "Camera follow centers the loaded basemap on the moving marker without changing playback."
      : "Camera follow is unavailable in the offline SVG overview; it applies after you load the optional MapLibre basemap.");
    setHidden("playback-reduced-motion-note", !reducedMotion);
    if (document.documentElement) toggleClass(document.documentElement, "reduced-motion", reducedMotion);
  }

  function updateAircraftInfo(snapshot) {
    const info = snapshot.info || core.unavailableInfo();
    setText("playback-aircraft-callsign", info.callsign);
    setText("playback-aircraft-registration", info.registration);
    setText("playback-aircraft-hex", info.hex);
    setText("playback-aircraft-altitude", info.altitude_text);
    setText("playback-aircraft-speed", info.speed_text);
    setText("playback-aircraft-heading", info.heading_text);
    setText("playback-aircraft-position", info.position);
    setText("playback-aircraft-time", info.recorded_fix_time_utc);
  }

  function updateMarker(snapshot) {
    if (!marker) return;
    if (!snapshot.marker_visible || !snapshot.position) {
      marker.style.display = "none";
      marker.setAttribute("visibility", "hidden");
      return;
    }
    marker.style.display = "";
    marker.setAttribute("visibility", "visible");
    const x = Number(snapshot.position.x) || 0;
    const y = Number(snapshot.position.y) || 0;
    let transform = "translate(" + x.toFixed(2) + " " + y.toFixed(2) + ")";
    const heading = snapshot.heading || core.headingState(null);
    toggleClass(marker, "neutral", heading.neutral);
    if (!heading.neutral && heading.available) {
      transform += " rotate(" + (Math.round(heading.deg * 100) / 100) + ")";
    }
    marker.setAttribute("transform", transform);
    marker.setAttribute("data-heading", heading.neutral ? "none" : String(heading.deg));
    marker.setAttribute("aria-label", heading.neutral
      ? "Moving aircraft marker; recorded heading unavailable"
      : "Moving aircraft marker; recorded heading " + Math.round(heading.deg) + " degrees");
  }

  function render() {
    currentSnapshot = core.stateAt(data, timeline, playerState.playhead_ms, { reducedMotion: reducedMotion });
    currentRoute = core.routeModeState(data, timeline, playerState.playhead_ms, playerState.route_mode, { reducedMotion: reducedMotion });
    updatePlaybackUi(currentSnapshot, currentRoute);
    updateAircraftInfo(currentSnapshot);
    updateMarker(currentSnapshot);
    updateRoute(currentRoute);
    listeners.forEach(function (listener) {
      try {
        listener(currentSnapshot, currentRoute, Object.assign({}, playerState), reducedMotion);
      } catch (error) {
        // A visualization listener must not break playback controls.
      }
    });
  }

  function stopAnimation() {
    if (animationFrame !== null && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(animationFrame);
    }
    animationFrame = null;
    lastFrameTime = null;
  }

  function startAnimation() {
    if (animationFrame !== null || typeof requestAnimationFrame !== "function") return;
    const frame = function (timestamp) {
      animationFrame = null;
      if (!playerState.playing) {
        lastFrameTime = null;
        return;
      }
      if (lastFrameTime === null) lastFrameTime = timestamp;
      const wallDelta = Math.max(0, timestamp - lastFrameTime);
      lastFrameTime = timestamp;
      playerState = core.playerTransition(playerState, { type: "tick", wall_delta_ms: wallDelta }, timeline);
      render();
      if (playerState.playing) {
        animationFrame = requestAnimationFrame(frame);
      } else {
        lastFrameTime = null;
      }
    };
    animationFrame = requestAnimationFrame(frame);
  }

  function dispatch(action) {
    playerState = core.playerTransition(playerState, action, timeline);
    if (playerState.playing) startAnimation();
    else stopAnimation();
    render();
    return Object.assign({}, playerState);
  }

  function selectFix(rawID) {
    const id = Number(rawID);
    const point = (data.fixes || []).find(function (item) { return item.id === id; });
    if (!point) return false;
    const detailsEmpty = byId("fix-details-empty");
    const detailsValues = byId("fix-details-values");
    if (plot) {
      plot.querySelectorAll("circle.point[data-fix-id]").forEach(function (node) {
        const selected = node.getAttribute("data-fix-id") === String(id);
        if (node.classList) node.classList.toggle("selected", selected);
        node.setAttribute("aria-pressed", selected ? "true" : "false");
      });
    }
    setText("fix-detail-number", point.id);
    setText("fix-detail-time", point.time_utc);
    setText("fix-detail-aircraft", point.aircraft);
    setText("fix-detail-position", point.position);
    setText("fix-detail-altitude", point.altitude);
    setText("fix-detail-speed", point.speed);
    if (detailsEmpty) detailsEmpty.hidden = true;
    if (detailsValues) detailsValues.hidden = false;
    if (window.__trackHTMLMap && typeof window.__trackHTMLMap.highlightFix === "function") {
      window.__trackHTMLMap.highlightFix(id);
    }
    return true;
  }

  if (playButton) playButton.addEventListener("click", function () { dispatch({ type: "play" }); });
  if (pauseButton) pauseButton.addEventListener("click", function () { dispatch({ type: "pause" }); });
  if (restartButton) restartButton.addEventListener("click", function () { dispatch({ type: "restart" }); });
  if (timelineInput) {
    timelineInput.addEventListener("input", function () {
      dispatch({ type: "scrub", time_ms: Number(timelineInput.value) });
    });
  }
  if (speedSelect) {
    speedSelect.addEventListener("change", function () {
      dispatch({ type: "set_speed", speed: Number(speedSelect.value) });
    });
  }
  if (routeSelect) {
    routeSelect.addEventListener("change", function () {
      dispatch({ type: "set_route_mode", mode: routeSelect.value });
    });
  }
  if (followCheckbox) {
    followCheckbox.addEventListener("change", function () {
      dispatch({ type: "set_follow", follow: followCheckbox.checked === true });
    });
  }
  if (plot) {
    plot.querySelectorAll("circle.point[data-fix-id]").forEach(function (node) {
      node.addEventListener("click", function () { selectFix(node.getAttribute("data-fix-id")); });
      node.addEventListener("keydown", function (event) {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          selectFix(node.getAttribute("data-fix-id"));
        }
      });
    });
  }
  document.addEventListener("keydown", function (event) {
    if (isInteractiveShortcutTarget(event.target)) return;
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key === " " || event.key === "Spacebar") {
      event.preventDefault();
      dispatch({ type: playerState.playing ? "pause" : "play" });
    } else if (event.key === "r" || event.key === "R") {
      event.preventDefault();
      dispatch({ type: "restart" });
    } else if (event.key === "Home") {
      event.preventDefault();
      dispatch({ type: "scrub", time_ms: 0 });
    } else if (event.key === "End") {
      event.preventDefault();
      dispatch({ type: "scrub", time_ms: timeline.duration_ms });
    } else if (event.key === "ArrowLeft") {
      event.preventDefault();
      dispatch({ type: "previous_fix" });
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      dispatch({ type: "next_fix" });
    }
  });
  if (reduceQuery && typeof reduceQuery.addEventListener === "function") {
    reduceQuery.addEventListener("change", function (event) {
      reducedMotion = Boolean(event.matches);
      render();
    });
  } else if (reduceQuery && typeof reduceQuery.addListener === "function") {
    reduceQuery.addListener(function (event) {
      reducedMotion = Boolean(event.matches);
      render();
    });
  }

  const api = {
    getData: function () { return data; },
    getTimeline: function () { return timeline; },
    getPlayerState: function () { return Object.assign({}, playerState); },
    getSnapshot: function () { return currentSnapshot; },
    getRouteState: function () { return currentRoute; },
    isReducedMotion: function () { return reducedMotion; },
    setBasemapReady: function (ready) {
      mapReady = ready === true;
      updatePlaybackUi(currentSnapshot, currentRoute);
    },
    subscribe: function (listener) {
      if (typeof listener !== "function") return function () {};
      listeners.push(listener);
      try {
        listener(currentSnapshot, currentRoute, Object.assign({}, playerState), reducedMotion);
      } catch (error) {
        // Initial listener failure must not block controls.
      }
      return function () {
        const index = listeners.indexOf(listener);
        if (index >= 0) listeners.splice(index, 1);
      };
    },
    dispatch: dispatch,
    selectFix: selectFix,
  };
  window.__aerolatchPlayback = api;
  render();
})();
