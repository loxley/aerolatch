(function () {
  "use strict";
  const dataSchema = "aerolatch.track-live/v1";
  const liveCore = window.AerolatchLiveCore;
  if (!liveCore) return;
  const svgNS = "http://www.w3.org/2000/svg";
  const connectionNode = document.getElementById("live-connection");
  const plot = document.getElementById("live-plot");
  const gridGroup = document.getElementById("live-grid");
  const linesGroup = document.getElementById("live-route-lines");
  const pointsGroup = document.getElementById("live-route-points");
  const markerNode = document.getElementById("live-marker");
  const followBox = document.getElementById("live-follow");
  const reduceQuery = typeof window.matchMedia === "function"
    ? window.matchMedia("(prefers-reduced-motion: reduce)")
    : { matches: false, addEventListener: null, addListener: null };

  let currentState = null;
  let selectedFixID = 0;
  let connectionState = "connecting";
  let revision = 0;
  let closeCount = 0;
  let sessionClosed = false;
  let follow = false;
  let mapReady = false;
  let eventSource = null;
  let lastPlotKey = "";
  let reducedMotion = Boolean(reduceQuery.matches);
  const listeners = [];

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
  function valueOrUnavailable(value) { return value === null || value === undefined || value === "" ? "unavailable" : String(value); }
  function svgElement(name) { return document.createElementNS(svgNS, name); }
  function clearNode(node) {
    if (!node) return;
    while (node.firstChild) node.removeChild(node.firstChild);
  }
  function setConnection(nextState, label) {
    connectionState = nextState;
    if (!connectionNode) return;
    connectionNode.setAttribute("data-state", nextState);
    connectionNode.textContent = label;
  }
  function notify() {
    const options = {
      follow: follow === true,
      reducedMotion: reducedMotion === true,
      mapReady: mapReady === true,
      connection: connectionState,
    };
    listeners.forEach(function (listener) {
      try {
        listener(currentState, options);
      } catch (error) {
        // Map or visualization errors must not break live status rendering.
      }
    });
  }
  function updateFollowNote() {
    const node = byId("live-follow-note");
    if (!node) return;
    node.textContent = mapReady
      ? "Camera follow centers the loaded basemap on the current marker without changing live tracking."
      : "Camera follow is unavailable in the offline SVG overview; it applies after you load the optional MapLibre basemap.";
  }
  function applyReducedMotion() {
    if (document.documentElement) toggleClass(document.documentElement, "reduced-motion", reducedMotion);
    setHidden("live-reduced-motion-note", !reducedMotion);
    notify();
  }

  function updateFreshness() {
    const state = currentState;
    if (!state) return;
    const now = Date.now();
    setText("live-last-update", state.updated_at_utc || "unavailable");
    setText("live-last-poll", state.checked_at_utc || "unavailable");
    const lastFix = liveCore.effectiveLastFix(state);
    setText("live-last-fix", lastFix.time_utc || "unavailable");
    const fixAge = lastFix.time_ms === null || lastFix.time_ms === undefined
      ? null
      : now - Number(lastFix.time_ms);
    const dataReference = state.checked_at_ms !== null && state.checked_at_ms !== undefined
      ? Number(state.checked_at_ms)
      : Number(state.updated_at_ms);
    const dataAge = Number.isFinite(dataReference) ? now - dataReference : null;
    setText("live-fix-age", liveCore.formatAge(fixAge));
    setText("live-data-age", liveCore.formatAge(dataAge));
    const staleAfter = Number(state.stale_after_ms);
    const updatedAt = Number(state.updated_at_ms);
    const stale = Number.isFinite(staleAfter) && Number.isFinite(updatedAt) && (now - updatedAt) > staleAfter;
    setHidden("live-stale-note", !stale);
    if (stale) {
      setText("live-stale-note", "Data is stale: no live update within " + liveCore.formatAge(staleAfter) + ".");
    }
  }

  function renderTelemetry(state) {
    const telemetry = state.telemetry || {};
    setText("live-telemetry-callsign", valueOrUnavailable(telemetry.callsign));
    setText("live-telemetry-registration", valueOrUnavailable(telemetry.registration));
    setText("live-telemetry-hex", valueOrUnavailable(telemetry.hex));
    setText("live-telemetry-type", valueOrUnavailable(telemetry.type));
    setText("live-telemetry-on-ground", liveCore.formatOnGround(telemetry.on_ground));
    setText("live-telemetry-altitude", valueOrUnavailable(telemetry.altitude_text));
    setText("live-telemetry-speed", valueOrUnavailable(telemetry.speed_text));
    setText("live-telemetry-heading", valueOrUnavailable(telemetry.heading_text));
    setText("live-telemetry-vertical-rate", valueOrUnavailable(telemetry.vertical_rate_text));
    setText("live-telemetry-position", valueOrUnavailable(telemetry.position));
    const lastFix = liveCore.effectiveLastFix(state);
    setText("live-telemetry-fix-time", lastFix.time_utc);
  }

  function renderStatus(state) {
    const telemetry = state.telemetry || {};
    setText("live-flight-status", valueOrUnavailable(state.status));
    setText("live-flight-error", valueOrUnavailable(state.error));
    setText("live-retry-at", valueOrUnavailable(state.retry_at_utc));
    setText("live-tracking-state", valueOrUnavailable(state.tracking_state));
    setText("live-tracking-reason", valueOrUnavailable(state.tracking_reason));
    const noCurrent = byId("live-no-current-fix");
    if (state.awaiting_first_snapshot) {
      if (noCurrent) {
        noCurrent.hidden = false;
        noCurrent.textContent = "No current fix — waiting for the first live snapshot.";
      }
    } else if (!telemetry.has_current_fix) {
      if (noCurrent) {
        noCurrent.hidden = false;
        const error = state.error ? " (" + state.error + ")" : "";
        noCurrent.textContent = "No current fix — latest status: " + valueOrUnavailable(state.status) + error;
      }
    } else if (noCurrent) {
      noCurrent.hidden = true;
    }
    const historyNode = byId("live-history-note");
    if (historyNode) {
      historyNode.hidden = state.history_truncated !== true;
      if (state.history_truncated === true) {
        historyNode.textContent = "History truncated: showing the latest " + valueOrUnavailable(state.max_fixes) +
          " retained fixes (fixes before " + valueOrUnavailable(state.evicted_before_fix_id) + " were evicted).";
      }
    }
  }

  function renderMarker(state) {
    if (!markerNode) return;
    const telemetry = state.telemetry || {};
    if (!telemetry.has_current_fix || !telemetry.marker_visible ||
        telemetry.svg_x === null || telemetry.svg_x === undefined ||
        telemetry.svg_y === null || telemetry.svg_y === undefined) {
      markerNode.setAttribute("hidden", "hidden");
      markerNode.style.display = "none";
      markerNode.setAttribute("visibility", "hidden");
      toggleClass(markerNode, "neutral", true);
      markerNode.setAttribute("data-heading", "none");
      markerNode.setAttribute("aria-label", "Current aircraft marker; no current fix");
      return;
    }
    markerNode.removeAttribute("hidden");
    markerNode.style.display = "";
    markerNode.setAttribute("visibility", "visible");
    const x = Number(telemetry.svg_x);
    const y = Number(telemetry.svg_y);
    let transform = "translate(" + x.toFixed(2) + " " + y.toFixed(2) + ")";
    const heading = telemetry.heading_deg === null || telemetry.heading_deg === undefined
      ? null
      : Number(telemetry.heading_deg);
    const neutral = heading === null || !Number.isFinite(heading);
    toggleClass(markerNode, "neutral", neutral);
    if (!neutral) transform += " rotate(" + (Math.round(heading * 100) / 100) + ")";
    markerNode.setAttribute("transform", transform);
    markerNode.setAttribute("data-heading", neutral ? "none" : String(heading));
    markerNode.setAttribute("aria-label", neutral
      ? "Current aircraft marker; heading unavailable"
      : "Current aircraft marker; heading " + Math.round(heading) + " degrees");
  }

  function plotKey(state) {
    const fixes = Array.isArray(state.fixes) ? state.fixes : [];
    const projection = state.projection || {};
    const parts = [
      String(projection.fitted), String(projection.center_x), String(projection.center_y),
      String(projection.mid_lat), String(projection.mid_lon), String(projection.cos_lat),
      String(projection.scale), String(projection.min_lat), String(projection.max_lat),
      String(projection.min_lon), String(projection.max_lon),
    ];
    fixes.forEach(function (fix) {
      parts.push(String(fix.id), String(fix.segment), String(fix.svg_x), String(fix.svg_y));
    });
    return parts.join("|");
  }

  function renderPlot(state) {
    if (!plot || !gridGroup || !linesGroup || !pointsGroup) return;
    const key = plotKey(state);
    if (key === lastPlotKey) return;
    lastPlotKey = key;
    clearNode(gridGroup);
    clearNode(linesGroup);
    clearNode(pointsGroup);
    const projection = state.projection || {};
    const gridLines = Array.isArray(projection.grid_lines) ? projection.grid_lines : [];
    gridLines.forEach(function (grid) {
      const line = svgElement("line");
      line.setAttribute("class", "grid-line");
      line.setAttribute("x1", String(grid.x1));
      line.setAttribute("y1", String(grid.y1));
      line.setAttribute("x2", String(grid.x2));
      line.setAttribute("y2", String(grid.y2));
      gridGroup.appendChild(line);
      if (grid.has_text === true && grid.label) {
        const label = svgElement("text");
        label.setAttribute("class", "grid-label");
        label.setAttribute("x", String(grid.label_x));
        label.setAttribute("y", String(grid.label_y));
        label.setAttribute("text-anchor", String(grid.anchor));
        label.textContent = String(grid.label);
        gridGroup.appendChild(label);
      }
    });
    const fixes = Array.isArray(state.fixes) ? state.fixes : [];
    if (fixes.length > 0 && projection.fitted) {
      let currentSegment = null;
      let currentPoints = [];
      const flush = function () {
        if (currentPoints.length > 1) {
          const polyline = svgElement("polyline");
          polyline.setAttribute("class", "track-line");
          polyline.setAttribute("data-segment", String(currentSegment));
          polyline.setAttribute("points", currentPoints.join(" "));
          linesGroup.appendChild(polyline);
        }
        currentPoints = [];
      };
      fixes.forEach(function (fix) {
        const segment = Number(fix.segment);
        if (currentSegment === null) currentSegment = segment;
        if (segment !== currentSegment) {
          flush();
          currentSegment = segment;
        }
        currentPoints.push(Number(fix.svg_x).toFixed(2) + "," + Number(fix.svg_y).toFixed(2));
      });
      flush();
    }
    fixes.forEach(function (fix) {
      const point = svgElement("circle");
      let className = "point";
      if (Number(fix.id) === selectedFixID) className += " selected";
      point.setAttribute("class", className);
      point.setAttribute("cx", Number(fix.svg_x).toFixed(2));
      point.setAttribute("cy", Number(fix.svg_y).toFixed(2));
      point.setAttribute("r", "4");
      point.setAttribute("data-fix-id", String(fix.id));
      point.setAttribute("tabindex", "0");
      point.setAttribute("role", "button");
      point.setAttribute("aria-label", valueOrUnavailable(fix.title));
      const title = svgElement("title");
      title.textContent = valueOrUnavailable(fix.title);
      point.appendChild(title);
      point.addEventListener("click", function () { selectFix(fix.id); });
      point.addEventListener("keydown", function (event) {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          event.stopPropagation();
          selectFix(fix.id);
        }
      });
      pointsGroup.appendChild(point);
    });
  }

  function selectedFix(state) {
    if (!state || selectedFixID <= 0) return null;
    const fixes = Array.isArray(state.fixes) ? state.fixes : [];
    for (let index = 0; index < fixes.length; index++) {
      if (Number(fixes[index].id) === selectedFixID) return fixes[index];
    }
    return null;
  }
  function updateSelectionDom() {
    if (!pointsGroup) return;
    const nodes = pointsGroup.querySelectorAll("circle.point[data-fix-id]");
    nodes.forEach(function (node) {
      const selected = Number(node.getAttribute("data-fix-id")) === selectedFixID;
      if (node.classList) node.classList.toggle("selected", selected);
    });
  }
  function clearSelection() {
    selectedFixID = 0;
    setHidden("live-fix-details-empty", false);
    setHidden("live-fix-details-values", true);
    updateSelectionDom();
  }
  function selectFix(rawID) {
    const id = Number(rawID);
    if (!Number.isFinite(id)) return false;
    const target = (Array.isArray(currentState && currentState.fixes) ? currentState.fixes : []).find(function (item) { return Number(item.id) === id; });
    if (!target) return false;
    selectedFixID = id;
    updateSelectionDom();
    setText("live-fix-detail-number", target.id);
    setText("live-fix-detail-time", target.time_utc);
    setText("live-fix-detail-aircraft", target.aircraft);
    setText("live-fix-detail-position", target.position);
    setText("live-fix-detail-altitude", target.altitude);
    setText("live-fix-detail-speed", target.speed);
    setText("live-fix-detail-heading", target.heading);
    setText("live-fix-detail-vertical-rate", target.vertical_rate);
    setHidden("live-fix-details-empty", true);
    setHidden("live-fix-details-values", false);
    if (window.__trackLiveMap && typeof window.__trackLiveMap.highlightFix === "function") {
      window.__trackLiveMap.highlightFix(id);
    }
    return true;
  }

  function trimFixes(state) {
    const maxFixes = Number(state.max_fixes);
    if (!Array.isArray(state.fixes)) state.fixes = [];
    if (Number.isFinite(maxFixes) && maxFixes > 0 && state.fixes.length > maxFixes) {
      state.fixes = state.fixes.slice(state.fixes.length - maxFixes);
    }
    const evictedBefore = Number(state.evicted_before_fix_id);
    if (Number.isFinite(evictedBefore) && evictedBefore > 0) {
      state.fixes = state.fixes.filter(function (fix) { return Number(fix.id) >= evictedBefore; });
    }
  }

  function render() {
    if (!currentState) return;
    if (selectedFixID > 0 && !selectedFix(currentState)) {
      clearSelection();
    }
    renderTelemetry(currentState);
    renderStatus(currentState);
    updateFreshness();
    renderPlot(currentState);
    renderMarker(currentState);
    updateFollowNote();
    notify();
  }

  function reprojectState(state) {
    state.fixes = liveCore.reprojectFixes(state.fixes || [], state.projection, state.segments);
    const telemetry = state.telemetry || {};
    if (telemetry.has_current_fix === true && telemetry.current_fix_id) {
      const currentID = Number(telemetry.current_fix_id);
      for (let index = 0; index < state.fixes.length; index++) {
        if (Number(state.fixes[index].id) === currentID) {
          telemetry.svg_x = state.fixes[index].svg_x;
          telemetry.svg_y = state.fixes[index].svg_y;
          break;
        }
      }
    }
    state.telemetry = telemetry;
  }

  function applyFullState(nextState) {
    if (!nextState || typeof nextState !== "object") return;
    const state = Object.assign({}, nextState);
    state.fixes = Array.isArray(state.fixes) ? state.fixes.slice() : [];
    state.segments = Array.isArray(state.segments) ? state.segments.slice() : [];
    state.gaps = Array.isArray(state.gaps) ? state.gaps.slice() : [];
    state.telemetry = Object.assign({}, nextState.telemetry || {});
    trimFixes(state);
    reprojectState(state);
    currentState = state;
    revision = Number(state.revision) || 0;
    lastPlotKey = "";
    render();
  }

  function applyUpdate(update) {
    if (!update || typeof update !== "object") return;
    if (!currentState) {
      applyFullState(update);
      return;
    }
    const merged = Object.assign({}, currentState, update);
    merged.fixes = Array.isArray(currentState.fixes) ? currentState.fixes.slice() : [];
    const incomingFixes = Array.isArray(update.fixes) ? update.fixes : [];
    incomingFixes.forEach(function (fix) {
      if (!merged.fixes.some(function (existing) { return Number(existing.id) === Number(fix.id); })) {
        merged.fixes.push(fix);
      }
    });
    if (update.segments !== undefined) merged.segments = update.segments;
    if (update.gaps !== undefined) merged.gaps = update.gaps;
    if (update.projection !== undefined) merged.projection = update.projection;
    merged.telemetry = Object.assign({}, currentState.telemetry || {}, update.telemetry || {});
    trimFixes(merged);
    reprojectState(merged);
    currentState = merged;
    revision = Number(update.revision) || revision;
    render();
  }

  function parseEventData(event) {
    try {
      return JSON.parse(event.data || "{}");
    } catch (error) {
      return null;
    }
  }

  function connect() {
    if (typeof window.EventSource !== "function") {
      setConnection("closed", "Session ended (EventSource unavailable)");
      return;
    }
    setConnection("connecting", "Connecting");
    eventSource = new window.EventSource("events");
    eventSource.onerror = function () {
      if (sessionClosed) return;
      setConnection("reconnecting", "Reconnecting");
    };
    eventSource.addEventListener("state", function (event) {
      const state = parseEventData(event);
      if (!state) return;
      if (state.schema && state.schema !== dataSchema) return;
      applyFullState(state);
      if (!sessionClosed) setConnection("live", "Live");
    });
    eventSource.addEventListener("update", function (event) {
      const update = parseEventData(event);
      if (!update) return;
      if (update.schema && update.schema !== dataSchema) return;
      applyUpdate(update);
      if (!sessionClosed) setConnection("live", "Live");
    });
    eventSource.addEventListener("closed", function () {
      sessionClosed = true;
      closeCount += 1;
      if (eventSource) {
        eventSource.close();
        eventSource = null;
      }
      setConnection("closed", "Session ended");
      notify();
    });
  }

  if (followBox) {
    follow = followBox.checked === true;
    followBox.addEventListener("change", function () {
      follow = followBox.checked === true;
      notify();
    });
  }
  applyReducedMotion();
  if (reduceQuery && typeof reduceQuery.addEventListener === "function") {
    reduceQuery.addEventListener("change", function (event) {
      reducedMotion = Boolean(event.matches);
      applyReducedMotion();
    });
  } else if (reduceQuery && typeof reduceQuery.addListener === "function") {
    reduceQuery.addListener(function (event) {
      reducedMotion = Boolean(event.matches);
      applyReducedMotion();
    });
  }

  const api = {
    getConnection: function () { return connectionState; },
    getRevision: function () { return revision; },
    getState: function () { return currentState; },
    getSnapshot: function () {
      if (!currentState) return null;
      return {
        revision: currentState.revision,
        connection: connectionState,
        awaiting_first_snapshot: currentState.awaiting_first_snapshot,
        status: currentState.status,
        error: currentState.error,
        retry_at_utc: currentState.retry_at_utc,
        checked_at_utc: currentState.checked_at_utc,
        updated_at_utc: currentState.updated_at_utc,
        tracking_state: currentState.tracking_state,
        tracking_reason: currentState.tracking_reason,
        telemetry: currentState.telemetry,
      };
    },
    getSelectedFixId: function () { return selectedFixID; },
    getCloses: function () { return closeCount; },
    isReducedMotion: function () { return reducedMotion; },
    getFollow: function () { return follow; },
    setBasemapReady: function (ready) {
      mapReady = ready === true;
      updateFollowNote();
      notify();
    },
    selectFix: selectFix,
    subscribe: function (listener) {
      if (typeof listener !== "function") return function () {};
      listeners.push(listener);
      try {
        listener(currentState, {
          follow: follow === true,
          reducedMotion: reducedMotion === true,
          mapReady: mapReady === true,
          connection: connectionState,
        });
      } catch (error) {
        // Initial listener failure must not break live updates.
      }
      return function () {
        const index = listeners.indexOf(listener);
        if (index >= 0) listeners.splice(index, 1);
      };
    },
  };
  window.__aerolatchLive = api;
  window.setInterval(updateFreshness, 1000);
  connect();
})();
