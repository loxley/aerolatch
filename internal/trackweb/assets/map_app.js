(function () {
  "use strict";
  const dataNode = document.getElementById("track-map-data");
  if (!dataNode) return;
  let data;
  try {
    data = JSON.parse(dataNode.textContent || "{}");
  } catch (error) {
    return;
  }
  data.points = Array.isArray(data.points) ? data.points : [];
  data.segments = Array.isArray(data.segments) ? data.segments : [];
  const playback = window.__aerolatchPlayback || null;
  const playbackData = playback ? playback.getData() : null;
  const offlineStatus = document.getElementById("basemap-status");
  const loadButton = document.getElementById("load-basemap");
  const state = {
    data: data,
    map: null,
    mapInitialized: false,
    mapReady: false,
    mapIdle: false,
    routeLayersAdded: false,
    selectedFixID: null,
    lastMapError: null,
    mapMarker: null,
    appliedTrailKey: null,
    currentTailSignature: "",
    lastFollowCenterKey: null,
    lastFollowActive: false,
    metrics: emptyMetrics(),
  };
  window.__trackHTMLMap = state;

  function emptyMetrics() {
    return {
      routeSourceBuilds: 0,
      routeSourceSetDataCalls: 0,
      routeFeatureCount: 0,
      routeEdgeFeatureCount: 0,
      completedTrailUpdates: 0,
      completedTrailLastSegment: -1,
      completedTrailLastFix: -1,
      completedTrailMode: null,
      currentTailSetDataCalls: 0,
      currentTailLastCoordinateCount: 0,
      currentTailMaxCoordinateCount: 0,
      mapSyncCalls: 0,
    };
  }

  function highlightFix(rawID) {
    const id = Number(rawID);
    if (!Number.isFinite(id)) return;
    state.selectedFixID = id;
    if (state.map && state.map.getLayer("track-route-points")) {
      state.map.setPaintProperty("track-route-points", "circle-stroke-width",
        ["case", ["==", ["get", "id"], id], 3, 1.5]);
      state.map.setPaintProperty("track-route-points", "circle-stroke-color",
        ["case", ["==", ["get", "id"], id], "#111111", "#ffffff"]);
    }
  }
  state.highlightFix = highlightFix;

  function selectFix(rawID) {
    if (playback && typeof playback.selectFix === "function") return playback.selectFix(rawID);
    highlightFix(rawID);
    return true;
  }
  window.__trackHTMLMap.selectFix = selectFix;

  function fitBasemap(map, points) {
    if (!points.length) return;
    const first = points[0];
    let minLat = 90, maxLat = -90, minDLon = 0, maxDLon = 0;
    points.forEach(function (point) {
      minLat = Math.min(minLat, point.lat);
      maxLat = Math.max(maxLat, point.lat);
      const delta = ((point.lon - first.lon + 540) % 360) - 180;
      minDLon = Math.min(minDLon, delta);
      maxDLon = Math.max(maxDLon, delta);
    });
    const clampedMinLat = Math.min(85, Math.max(-85, minLat));
    const clampedMaxLat = Math.min(85, Math.max(-85, maxLat));
    const latSpan = Math.max(clampedMaxLat - clampedMinLat, 0.02);
    const lonSpan = Math.max(maxDLon - minDLon, 0.02);
    const centerLat = Math.min(85, Math.max(-85, (clampedMinLat + clampedMaxLat) / 2));
    let centerLon = first.lon + (minDLon + maxDLon) / 2;
    centerLon = ((centerLon + 540) % 360) - 180;
    const mercY = function (latitude) {
      return Math.log(Math.tan(Math.PI / 4 + (latitude * Math.PI / 180) / 2));
    };
    const ySpan = Math.max(Math.abs(mercY(clampedMaxLat) - mercY(clampedMinLat)), 0.01);
    const width = map.getContainer().clientWidth || 960;
    const height = map.getContainer().clientHeight || 420;
    const padding = 48;
    const zoomX = Math.log2(Math.max(1, width - 2 * padding) / ((lonSpan / 360) * 512));
    const zoomY = Math.log2(Math.max(1, height - 2 * padding) / ((ySpan / (2 * Math.PI)) * 512));
    let zoom = Math.min(zoomX, zoomY, 12);
    if (!Number.isFinite(zoom)) zoom = 8;
    map.jumpTo({ center: [centerLon, centerLat], zoom: Math.max(0, zoom) });
  }

  function routeFeatures() {
    const features = [];
    if (playbackData && Array.isArray(playbackData.segments)) {
      playbackData.segments.forEach(function (segment) {
        (Array.isArray(segment.map_lines) ? segment.map_lines : []).forEach(function (line) {
          if (!Array.isArray(line) || line.length < 2) return;
          features.push({
            type: "Feature",
            properties: { kind: "route-segment", segment: Number(segment.index) },
            geometry: { type: "LineString", coordinates: line },
          });
        });
      });
    } else {
      data.segments.forEach(function (fragment, index) {
        if (!Array.isArray(fragment) || fragment.length < 2) return;
        features.push({
          type: "Feature",
          properties: { kind: "route-segment", segment: index },
          geometry: { type: "LineString", coordinates: fragment },
        });
      });
    }
    const fixPoints = playbackData && Array.isArray(playbackData.fixes)
      ? playbackData.fixes.map(function (fix) {
        return { id: fix.id, title: fix.title, lat: fix.lat, lon: fix.lon };
      })
      : data.points;
    fixPoints.forEach(function (point) {
      features.push({
        type: "Feature",
        properties: { kind: "fix", id: point.id, title: point.title },
        geometry: { type: "Point", coordinates: [point.lon, point.lat] },
      });
    });
    return features;
  }

  function routeEdgeFeatures() {
    const features = [];
    if (!playbackData || !Array.isArray(playbackData.fixes) || !Array.isArray(playbackData.segments)) {
      return features;
    }
    const fixes = playbackData.fixes;
    playbackData.segments.forEach(function (segment) {
      const start = Number(segment.start_fix);
      const end = Number(segment.end_fix);
      if (!Number.isFinite(start) || !Number.isFinite(end)) return;
      for (let index = start + 1; index <= end; index++) {
        const previous = fixes[index - 1];
        const next = fixes[index];
        if (!previous || !next) continue;
        const lines = antimeridianSegments([
          [Number(previous.lon), Number(previous.lat)],
          [Number(next.lon), Number(next.lat)],
        ]);
        lines.forEach(function (line) {
          features.push({
            type: "Feature",
            properties: {
              kind: "route-edge",
              segment: Number(segment.index),
              from_fix: index - 1,
              to_fix: index,
            },
            geometry: { type: "LineString", coordinates: line },
          });
        });
      }
    });
    return features;
  }

  function addRouteLayers(map) {
    if (map.getSource("track-route")) return;
    state.appliedTrailKey = null;
    state.currentTailSignature = "";
    state.lastFollowCenterKey = null;
    state.lastFollowActive = false;
    state.metrics = emptyMetrics();
    const fullRoute = routeFeatures();
    const edges = routeEdgeFeatures();
    state.metrics.routeSourceBuilds = 1;
    state.metrics.routeFeatureCount = fullRoute.length;
    state.metrics.routeEdgeFeatureCount = edges.length;
    map.addSource("track-route", { type: "geojson", data: { type: "FeatureCollection", features: fullRoute } });
    map.addSource("track-route-edges", { type: "geojson", data: { type: "FeatureCollection", features: edges } });
    map.addSource("track-current-tail", {
      type: "geojson",
      data: { type: "FeatureCollection", features: [] },
    });
    map.addLayer({
      id: "track-route-line",
      type: "line",
      source: "track-route",
      filter: ["all", ["==", ["geometry-type"], "LineString"], ["<", ["get", "segment"], 0]],
      layout: { "line-cap": "round", "line-join": "round", visibility: "none" },
      paint: { "line-color": "#d9480f", "line-width": 5, "line-opacity": 0.95 },
    });
    map.addLayer({
      id: "track-route-past",
      type: "line",
      source: "track-route",
      filter: ["all", ["==", ["geometry-type"], "LineString"], ["<", ["get", "segment"], 0]],
      layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": "#d9480f", "line-width": 5, "line-opacity": 0.95 },
    });
    map.addLayer({
      id: "track-route-active",
      type: "line",
      source: "track-route-edges",
      filter: ["all", ["==", ["geometry-type"], "LineString"], ["==", ["get", "kind"], "route-edge"],
        ["==", ["get", "segment"], -1], ["<=", ["get", "to_fix"], -1]],
      layout: { "line-cap": "round", "line-join": "round", visibility: "none" },
      paint: { "line-color": "#d9480f", "line-width": 5, "line-opacity": 0.95 },
    });
    map.addLayer({
      id: "track-route-tail",
      type: "line",
      source: "track-current-tail",
      layout: { "line-cap": "round", "line-join": "round", visibility: "none" },
      paint: { "line-color": "#d9480f", "line-width": 5, "line-opacity": 1 },
    });
    map.addLayer({
      id: "track-route-points",
      type: "circle",
      source: "track-route",
      filter: ["all", ["==", ["geometry-type"], "Point"], ["==", ["get", "kind"], "fix"]],
      paint: { "circle-radius": 5, "circle-color": "#176da3", "circle-stroke-color": "#ffffff", "circle-stroke-width": 1.5 },
    });
    map.on("click", "track-route-points", function (event) {
      if (event.features && event.features.length > 0) {
        selectFix(event.features[0].properties.id);
      }
    });
    map.on("mouseenter", "track-route-points", function () { map.getCanvas().style.cursor = "pointer"; });
    map.on("mouseleave", "track-route-points", function () { map.getCanvas().style.cursor = ""; });
    state.routeLayersAdded = true;
  }

  function antimeridianSegments(coords) {
    if (!Array.isArray(coords) || coords.length < 2) return [];
    const lines = [];
    let current = [coords[0].slice(0, 2)];
    for (let index = 1; index < coords.length; index++) {
      const previous = coords[index - 1];
      const next = coords[index];
      const delta = next[0] - previous[0];
      if (delta > 180 || delta < -180) {
        let edge = 180;
        let otherEdge = -180;
        let adjustedNext = next[0] + 360;
        if (delta > 180) {
          edge = -180;
          otherEdge = 180;
          adjustedNext = next[0] - 360;
        }
        const span = adjustedNext - previous[0];
        const fraction = span !== 0 ? (edge - previous[0]) / span : 0;
        const crossingLat = previous[1] + fraction * (next[1] - previous[1]);
        current.push([edge, crossingLat]);
        if (current.length >= 2) lines.push(current);
        current = [[otherEdge, crossingLat], [next[0], next[1]]];
      } else {
        current.push([next[0], next[1]]);
      }
    }
    if (current.length >= 2) lines.push(current);
    return lines;
  }

  function ensureMapMarker(map) {
    if (state.mapMarker) return state.mapMarker;
    if (typeof maplibregl === "undefined" || typeof maplibregl.Marker !== "function") return null;
    const element = document.createElement("div");
    element.className = "playback-map-marker neutral";
    element.setAttribute("aria-label", "Moving aircraft marker");
    const arrow = document.createElement("span");
    arrow.className = "playback-map-marker-arrow";
    const dot = document.createElement("span");
    dot.className = "playback-map-marker-dot";
    element.appendChild(arrow);
    element.appendChild(dot);
    state.mapMarker = new maplibregl.Marker({ element: element, anchor: "center" })
      .setLngLat([data.points.length ? data.points[0].lon : 0, data.points.length ? data.points[0].lat : 0])
      .addTo(map);
    return state.mapMarker;
  }

  function lastRecordedFixIndex(snapshot) {
    if (snapshot && snapshot.state === "interpolated" && snapshot.from_fix_index !== null && snapshot.from_fix_index !== undefined) {
      return Number(snapshot.from_fix_index);
    }
    if (snapshot && snapshot.fix_index !== null && snapshot.fix_index !== undefined) {
      return Number(snapshot.fix_index);
    }
    return -1;
  }

  function updateMapRouteLayers(map, route, snapshot) {
    const complete = route.mode === "complete";
    const completed = Number(route.completed_segments) || 0;
    const lastRecorded = lastRecordedFixIndex(snapshot);
    const activeIndex = Number(route.active_segment_index);
    const hasActive = !complete && activeIndex >= 0 && lastRecorded >= 0 &&
      snapshot && snapshot.marker_visible !== false;
    const trailKey = [route.mode, completed, hasActive ? activeIndex : -1, hasActive ? lastRecorded : -1].join(":");
    if (state.appliedTrailKey === trailKey) return;
    map.setLayoutProperty("track-route-line", "visibility", complete ? "visible" : "none");
    map.setFilter("track-route-line", complete
      ? ["all", ["==", ["geometry-type"], "LineString"]]
      : ["all", ["==", ["geometry-type"], "LineString"], ["==", ["get", "kind"], "route-segment"], ["<", ["get", "segment"], 0]]);
    map.setLayoutProperty("track-route-past", "visibility", complete ? "none" : "visible");
    map.setFilter("track-route-past", [
      "all", ["==", ["geometry-type"], "LineString"],
      ["<", ["get", "segment"], complete ? 0 : completed],
    ]);
    map.setLayoutProperty("track-route-active", "visibility", hasActive ? "visible" : "none");
    map.setFilter("track-route-active", [
      "all", ["==", ["geometry-type"], "LineString"], ["==", ["get", "kind"], "route-edge"],
      ["==", ["get", "segment"], hasActive ? activeIndex : -1],
      ["<=", ["get", "to_fix"], hasActive ? lastRecorded : -1],
    ]);
    map.setLayoutProperty("track-route-tail", "visibility", hasActive ? "visible" : "none");
    state.appliedTrailKey = trailKey;
    state.metrics.completedTrailUpdates += 1;
    state.metrics.completedTrailLastSegment = hasActive ? activeIndex : -1;
    state.metrics.completedTrailLastFix = hasActive ? lastRecorded : -1;
    state.metrics.completedTrailMode = route.mode;
  }

  function currentTailFeatures(snapshot, route) {
    if (route.mode !== "progressive") return [];
    if (!snapshot || snapshot.state !== "interpolated" || !snapshot.position) return [];
    if (snapshot.from_fix_index === null || snapshot.from_fix_index === undefined) return [];
    if (!playbackData || !Array.isArray(playbackData.fixes)) return [];
    const fromFix = playbackData.fixes[Number(snapshot.from_fix_index)];
    if (!fromFix) return [];
    const lines = antimeridianSegments([
      [Number(fromFix.lon), Number(fromFix.lat)],
      [Number(snapshot.position.lon), Number(snapshot.position.lat)],
    ]);
    return lines.map(function (line) {
      return {
        type: "Feature",
        properties: { kind: "tail", segment: Number(route.active_segment_index) },
        geometry: { type: "LineString", coordinates: line },
      };
    });
  }

  function tailSignature(features) {
    return features.map(function (feature) {
      return feature.geometry.coordinates.map(function (point) {
        return point[0] + "," + point[1];
      }).join(";");
    }).join("|");
  }

  function updateMapCurrentTail(map, snapshot, route) {
    const features = currentTailFeatures(snapshot, route);
    const signature = tailSignature(features);
    if (signature === state.currentTailSignature) return;
    const source = map.getSource("track-current-tail");
    if (source) source.setData({ type: "FeatureCollection", features: features });
    state.currentTailSignature = signature;
    let coordinateCount = 0;
    features.forEach(function (feature) {
      coordinateCount += feature.geometry.coordinates.length;
    });
    state.metrics.currentTailSetDataCalls += 1;
    state.metrics.currentTailLastCoordinateCount = coordinateCount;
    state.metrics.currentTailMaxCoordinateCount = Math.max(state.metrics.currentTailMaxCoordinateCount, coordinateCount);
  }

  function syncMapPlayback(snapshot, route, playerState) {
    if (!state.map || !state.mapReady) return;
    const map = state.map;
    const followState = playerState || (playback ? playback.getPlayerState() : null);
    const follow = Boolean(followState && followState.follow === true);
    if (!follow) {
      state.lastFollowCenterKey = null;
      state.lastFollowActive = false;
    } else if (!state.lastFollowActive) {
      state.lastFollowCenterKey = null;
      state.lastFollowActive = true;
    }
    state.metrics.mapSyncCalls += 1;
    if (map.getLayer("track-route-line")) {
      updateMapRouteLayers(map, route, snapshot);
      updateMapCurrentTail(map, snapshot, route);
    }
    const marker = ensureMapMarker(map);
    if (marker) {
      const element = marker.getElement();
      if (!snapshot.marker_visible || !snapshot.position) {
        element.style.display = "none";
      } else {
        element.style.display = "";
        marker.setLngLat([snapshot.position.lon, snapshot.position.lat]);
        const arrow = element.querySelector(".playback-map-marker-arrow");
        const heading = snapshot.heading || { neutral: true, available: false, deg: null };
        if (element.classList) element.classList.toggle("neutral", heading.neutral);
        if (arrow) {
          arrow.style.transform = heading.neutral || !heading.available
            ? "rotate(0deg)"
            : "rotate(" + (Math.round(heading.deg * 100) / 100) + "deg)";
        }
      }
      if (follow && snapshot.marker_visible && snapshot.position) {
        const center = [snapshot.position.lon, snapshot.position.lat];
        const centerKey = center[0] + "," + center[1];
        if (state.lastFollowCenterKey !== centerKey) {
          if (playback && playback.isReducedMotion()) {
            map.jumpTo({ center: center });
            state.lastFollowCenterKey = centerKey;
          } else if (typeof map.isEasing !== "function" || !map.isEasing()) {
            map.easeTo({ center: center, duration: 180, essential: true });
            state.lastFollowCenterKey = centerKey;
          }
        }
      }
    }
  }

  if (playback && typeof playback.subscribe === "function") {
    playback.subscribe(function (snapshot, route, playerState) {
      syncMapPlayback(snapshot, route, playerState);
    });
  }

  function reportBasemapUnavailable(error) {
    const message = error && error.message ? error.message : String(error);
    state.lastMapError = message;
    state.mapReady = false;
    state.mapIdle = false;
    state.routeLayersAdded = false;
    state.mapInitialized = false;
    state.appliedTrailKey = null;
    state.currentTailSignature = "";
    state.lastFollowCenterKey = null;
    state.lastFollowActive = false;
    if (playback) playback.setBasemapReady(false);
    if (state.mapMarker && typeof state.mapMarker.remove === "function") {
      try { state.mapMarker.remove(); } catch (ignored) {}
    }
    state.mapMarker = null;
    if (state.map && typeof state.map.remove === "function") {
      try { state.map.remove(); } catch (ignored) {}
    }
    state.map = null;
    window.__trackHTMLMap.map = null;
    loadButton.disabled = false;
    loadButton.textContent = "Retry OpenFreeMap basemap (external tile requests)";
    offlineStatus.textContent = "Basemap unavailable; offline plot and fix details remain usable: " + message;
  }

  loadButton.addEventListener("click", function () {
    if (state.mapInitialized) return;
    state.mapInitialized = true;
    loadButton.disabled = true;
    loadButton.textContent = "OpenFreeMap basemap loading...";
    offlineStatus.textContent = "Loading OpenFreeMap basemap from https://tiles.openfreemap.org; the offline plot above remains usable if requests fail. External style, tile, glyph and sprite requests reveal your IP address and viewed map area to OpenFreeMap.";
    if (typeof maplibregl === "undefined") {
      reportBasemapUnavailable("MapLibre GL JS did not load");
      return;
    }
    try {
      const map = new maplibregl.Map({
        container: "basemap-map",
        style: "https://tiles.openfreemap.org/styles/liberty",
        center: [data.points[0].lon, data.points[0].lat],
        zoom: 8,
        attributionControl: false,
        fadeDuration: 0,
      });
      state.map = map;
      window.__trackHTMLMap.map = map;
      map.addControl(new maplibregl.AttributionControl({ compact: false }), "bottom-right");
      map.addControl(new maplibregl.NavigationControl(), "top-right");
      map.on("style.load", function () {
        if (state.map !== map) return;
        try {
          addRouteLayers(map);
          state.mapReady = true;
          fitBasemap(map, playbackData && playbackData.fixes ? playbackData.fixes : data.points);
          if (playback) {
            playback.setBasemapReady(true);
            syncMapPlayback(playback.getSnapshot(), playback.getRouteState(), playback.getPlayerState());
            if (state.selectedFixID !== null) highlightFix(state.selectedFixID);
          } else if (state.selectedFixID !== null) {
            highlightFix(state.selectedFixID);
          }
          offlineStatus.textContent = "OpenFreeMap basemap loaded. External style, tile, glyph and sprite requests reveal your IP address and viewed map area to OpenFreeMap. The offline plot remains usable.";
        } catch (error) {
          reportBasemapUnavailable(error);
        }
      });
      map.on("idle", function () {
        if (state.map !== map) return;
        state.mapIdle = true;
      });
      map.on("error", function (event) {
        if (state.map !== map) return;
        const message = event && event.error && event.error.message ? event.error.message : String(event && event.error || event);
        state.lastMapError = message;
        if (state.mapReady) {
          offlineStatus.textContent = "Basemap tile request failed; loaded map remains usable and offline plot remains available: " + message;
          return;
        }
        reportBasemapUnavailable(message);
      });
      if (typeof window.addEventListener === "function") {
        window.addEventListener("resize", function () {
          if (state.map === map) map.resize();
        });
      }
    } catch (error) {
      reportBasemapUnavailable(error);
    }
  });
})();
