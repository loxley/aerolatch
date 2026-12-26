(function () {
  "use strict";
  const live = window.__aerolatchLive || null;
  const liveCore = window.AerolatchLiveCore || null;
  const loadButton = document.getElementById("load-basemap");
  const statusNode = document.getElementById("basemap-status");
  const state = {
    map: null,
    mapInitialized: false,
    mapReady: false,
    mapIdle: false,
    mapError: null,
    mapMarker: null,
    routeLayersAdded: false,
    hasFitted: false,
    selectedFixID: 0,
    lastRouteKey: "",
    lastFollowCenterKey: null,
    lastFollowActive: false,
    lastReducedMotion: false,
    metrics: {
      routeSourceBuilds: 0,
      routeSourceSetDataCalls: 0,
      markerUpdates: 0,
      mapSyncCalls: 0,
      cameraEaseCalls: 0,
      cameraJumpCalls: 0,
    },
    calls: [],
  };
  window.__trackLiveMap = state;

  function recordCameraCall(type, center) {
    const entry = { type: type, center: Array.isArray(center) ? center.slice() : center };
    if (liveCore && typeof liveCore.pushBoundedCall === "function") {
      liveCore.pushBoundedCall(state.calls, entry, liveCore.CALL_HISTORY_LIMIT || 200);
      return;
    }
    state.calls.push(entry);
    if (state.calls.length > 200) state.calls.splice(0, state.calls.length - 200);
  }

  function mapMarkerElement() {
    const element = document.createElement("div");
    element.className = "live-map-marker neutral";
    element.setAttribute("aria-label", "Current aircraft marker");
    const arrow = document.createElement("span");
    arrow.className = "live-map-marker-arrow";
    const dot = document.createElement("span");
    dot.className = "live-map-marker-dot";
    element.appendChild(arrow);
    element.appendChild(dot);
    return element;
  }

  function featureCollection(current) {
    const features = [];
    const segments = current && Array.isArray(current.segments) ? current.segments : [];
    segments.forEach(function (segment) {
      (Array.isArray(segment.map_lines) ? segment.map_lines : []).forEach(function (line) {
        if (!Array.isArray(line) || line.length < 2) return;
        features.push({
          type: "Feature",
          properties: { kind: "route-segment", segment: Number(segment.index) },
          geometry: { type: "LineString", coordinates: line },
        });
      });
    });
    const fixes = current && Array.isArray(current.fixes) ? current.fixes : [];
    fixes.forEach(function (fix) {
      features.push({
        type: "Feature",
        properties: { kind: "fix", id: Number(fix.id), title: fix.title || "" },
        geometry: { type: "Point", coordinates: [Number(fix.lon), Number(fix.lat)] },
      });
    });
    return { type: "FeatureCollection", features: features };
  }

  function routeKey(current) {
    if (!current) return "";
    const parts = [];
    const fixes = Array.isArray(current.fixes) ? current.fixes : [];
    fixes.forEach(function (fix) {
      parts.push(String(fix.id), String(fix.lat), String(fix.lon));
    });
    const segments = Array.isArray(current.segments) ? current.segments : [];
    segments.forEach(function (segment) {
      parts.push("s" + String(segment.index));
      (Array.isArray(segment.map_lines) ? segment.map_lines : []).forEach(function (line) {
        parts.push(JSON.stringify(line));
      });
    });
    return parts.join("|");
  }

  function fitBasemap(map, fixes) {
    if (!fixes.length) return;
    const first = fixes[0];
    let minLat = 90, maxLat = -90, minDLon = 0, maxDLon = 0;
    fixes.forEach(function (point) {
      minLat = Math.min(minLat, point.lat);
      maxLat = Math.max(maxLat, point.lat);
      const delta = ((point.lon - first.lon + 540) % 360) - 180;
      minDLon = Math.min(minDLon, delta);
      maxDLon = Math.max(maxDLon, delta);
    });
    const clampedMinLat = Math.min(85, Math.max(-85, minLat));
    const clampedMaxLat = Math.min(85, Math.max(-85, maxLat));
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

  function addRouteLayers(map, current) {
    if (map.getSource("live-route")) return;
    const features = featureCollection(current);
    state.metrics.routeSourceBuilds += 1;
    state.lastRouteKey = routeKey(current);
    map.addSource("live-route", { type: "geojson", data: features });
    map.addLayer({
      id: "live-route-line",
      type: "line",
      source: "live-route",
      filter: ["all", ["==", ["geometry-type"], "LineString"]],
      layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": "#0b7285", "line-width": 4, "line-opacity": 0.9 },
    });
    map.addLayer({
      id: "live-fix-points",
      type: "circle",
      source: "live-route",
      filter: ["all", ["==", ["geometry-type"], "Point"], ["==", ["get", "kind"], "fix"]],
      paint: { "circle-radius": 4.5, "circle-color": "#176da3", "circle-stroke-color": "#ffffff", "circle-stroke-width": 1.5 },
    });
    map.on("click", "live-fix-points", function (event) {
      if (event.features && event.features.length > 0 && live && typeof live.selectFix === "function") {
        live.selectFix(event.features[0].properties.id);
      }
    });
    map.on("mouseenter", "live-fix-points", function () { map.getCanvas().style.cursor = "pointer"; });
    map.on("mouseleave", "live-fix-points", function () { map.getCanvas().style.cursor = ""; });
    const element = mapMarkerElement();
    const initialFixes = current && Array.isArray(current.fixes) ? current.fixes : [];
    const initialLon = initialFixes.length ? Number(initialFixes[0].lon) : 0;
    const initialLat = initialFixes.length ? Number(initialFixes[0].lat) : 0;
    element.style.display = "none";
    state.mapMarker = new maplibregl.Marker({ element: element, anchor: "center" })
      .setLngLat([initialLon, initialLat])
      .addTo(map);
    state.routeLayersAdded = true;
  }

  function highlightFix(rawID) {
    const id = Number(rawID);
    if (!Number.isFinite(id)) return;
    state.selectedFixID = id;
    if (state.map && state.map.getLayer("live-fix-points")) {
      state.map.setPaintProperty("live-fix-points", "circle-stroke-width",
        ["case", ["==", ["get", "id"], id], 3, 1.5]);
      state.map.setPaintProperty("live-fix-points", "circle-stroke-color",
        ["case", ["==", ["get", "id"], id], "#111111", "#ffffff"]);
    }
  }
  state.highlightFix = highlightFix;

  function syncLiveMap(current, options) {
    if (!state.map || !state.mapReady) return;
    state.metrics.mapSyncCalls += 1;
    if (!current) return;
    const currentFixes = Array.isArray(current.fixes) ? current.fixes : [];
    if (!state.hasFitted && currentFixes.length > 0) {
      fitBasemap(state.map, currentFixes);
      state.hasFitted = true;
    }
    const key = routeKey(current);
    if (key !== state.lastRouteKey) {
      const source = state.map.getSource("live-route");
      if (source) {
        source.setData(featureCollection(current));
        state.lastRouteKey = key;
        state.metrics.routeSourceSetDataCalls += 1;
      }
    }
    const telemetry = current.telemetry || {};
    const follow = options && options.follow !== undefined
      ? options.follow === true
      : Boolean(live && live.getFollow());
    const reducedMotion = options && options.reducedMotion !== undefined
      ? options.reducedMotion === true
      : Boolean(live && live.isReducedMotion());
    if (!follow) {
      state.lastFollowCenterKey = null;
      state.lastFollowActive = false;
    } else if (!state.lastFollowActive) {
      state.lastFollowCenterKey = null;
      state.lastFollowActive = true;
    }
    if (reducedMotion && !state.lastReducedMotion) {
      state.lastFollowCenterKey = null;
    }
    state.lastReducedMotion = reducedMotion;
    const marker = state.mapMarker;
    if (!marker) return;
    const element = marker.getElement();
    const visible = telemetry.has_current_fix === true && telemetry.marker_visible === true &&
      telemetry.latitude !== null && telemetry.latitude !== undefined &&
      telemetry.longitude !== null && telemetry.longitude !== undefined;
    if (!visible) {
      element.style.display = "none";
      return;
    }
    element.style.display = "";
    marker.setLngLat([Number(telemetry.longitude), Number(telemetry.latitude)]);
    const heading = telemetry.heading_deg === null || telemetry.heading_deg === undefined
      ? null
      : Number(telemetry.heading_deg);
    const neutral = heading === null || !Number.isFinite(heading);
    if (element.classList) element.classList.toggle("neutral", neutral);
    const arrow = element.querySelector(".live-map-marker-arrow");
    if (arrow) {
      arrow.style.transform = neutral ? "rotate(0deg)" : "rotate(" + (Math.round(heading * 100) / 100) + "deg)";
    }
    state.metrics.markerUpdates += 1;
    if (follow) {
      const center = [Number(telemetry.longitude), Number(telemetry.latitude)];
      const centerKey = center[0] + "," + center[1];
      if (state.lastFollowCenterKey !== centerKey) {
        if (reducedMotion) {
          state.map.jumpTo({ center: center });
          state.metrics.cameraJumpCalls += 1;
          recordCameraCall("jump", center);
          state.lastFollowCenterKey = centerKey;
        } else if (typeof state.map.isEasing !== "function" || !state.map.isEasing()) {
          state.map.easeTo({ center: center, duration: 180, essential: true });
          state.metrics.cameraEaseCalls += 1;
          recordCameraCall("ease", center);
          state.lastFollowCenterKey = centerKey;
        }
      }
    }
  }

  function reportBasemapUnavailable(error) {
    const message = error && error.message ? error.message : String(error);
    state.lastMapError = message;
    state.mapReady = false;
    state.mapIdle = false;
    state.mapInitialized = false;
    state.routeLayersAdded = false;
    state.lastFollowCenterKey = null;
    state.lastFollowActive = false;
    state.lastRouteKey = "";
    state.hasFitted = false;
    if (live) live.setBasemapReady(false);
    if (state.mapMarker && typeof state.mapMarker.remove === "function") {
      try { state.mapMarker.remove(); } catch (ignored) {}
    }
    state.mapMarker = null;
    if (state.map && typeof state.map.remove === "function") {
      try { state.map.remove(); } catch (ignored) {}
    }
    state.map = null;
    state.mapError = message;
    if (loadButton) {
      loadButton.disabled = false;
      loadButton.textContent = "Retry OpenFreeMap basemap (external tile requests)";
    }
    if (statusNode) statusNode.textContent = "Basemap unavailable; offline plot and fix details remain usable: " + message;
  }

  let assetPromise = null;
  function ensureMapLibreAssets() {
    if (typeof window.maplibregl !== "undefined") return Promise.resolve();
    if (assetPromise) return assetPromise;
    assetPromise = new Promise(function (resolve, reject) {
      let link = document.getElementById("live-maplibre-css");
      const readyCSS = link
        ? Promise.resolve()
        : new Promise(function (resolveCSS, rejectCSS) {
          link = document.createElement("link");
          link.id = "live-maplibre-css";
          link.rel = "stylesheet";
          link.href = "assets/maplibre-gl.css";
          link.onload = function () { resolveCSS(); };
          link.onerror = function () { link.remove(); rejectCSS(new Error("MapLibre CSS did not load")); };
          document.head.appendChild(link);
        });
      readyCSS.then(function () {
        let script = document.getElementById("live-maplibre-js");
        if (script && typeof window.maplibregl !== "undefined") {
          resolve();
          return;
        }
        if (script && script.parentNode) script.parentNode.removeChild(script);
        script = document.createElement("script");
        script.id = "live-maplibre-js";
        script.src = "assets/maplibre-gl.js";
        script.async = true;
        script.addEventListener("load", function () {
          if (typeof window.maplibregl === "undefined") {
            reject(new Error("MapLibre GL JS did not load"));
            return;
          }
          resolve();
        });
        script.addEventListener("error", function () {
          if (script && script.parentNode) script.parentNode.removeChild(script);
          reject(new Error("MapLibre GL JS did not load"));
        });
        document.head.appendChild(script);
      }).catch(function (error) {
        reject(error);
      });
    }).catch(function (error) {
      assetPromise = null;
      throw error;
    });
    return assetPromise;
  }

  function startMap() {
    if (!loadButton || state.mapInitialized) return;
    state.mapInitialized = true;
    loadButton.disabled = true;
    loadButton.textContent = "OpenFreeMap basemap loading...";
    if (statusNode) {
      statusNode.textContent = "Loading OpenFreeMap basemap from https://tiles.openfreemap.org; the offline plot above remains usable if requests fail. External style, tile, glyph and sprite requests reveal your IP address and viewed map area to OpenFreeMap.";
    }
    ensureMapLibreAssets().then(function () {
      if (typeof maplibregl === "undefined" || typeof maplibregl.Map !== "function") {
        throw new Error("MapLibre GL JS did not load");
      }
      const current = live ? live.getState() : null;
      const fixes = current && Array.isArray(current.fixes) ? current.fixes : [];
      const center = fixes.length > 0
        ? [Number(fixes[0].lon), Number(fixes[0].lat)]
        : [0, 0];
      let map;
      try {
        map = new maplibregl.Map({
          container: "basemap-map",
          style: "https://tiles.openfreemap.org/styles/liberty",
          center: center,
          zoom: 8,
          attributionControl: false,
          fadeDuration: 0,
        });
      } catch (error) {
        throw error;
      }
      state.map = map;
      map.addControl(new maplibregl.AttributionControl({ compact: false }), "bottom-right");
      map.addControl(new maplibregl.NavigationControl(), "top-right");
      map.on("style.load", function () {
        if (state.map !== map) return;
        try {
          const latest = live ? live.getState() : null;
          addRouteLayers(map, latest);
          state.mapReady = true;
          const latestFixes = latest && Array.isArray(latest.fixes) ? latest.fixes : [];
          if (latestFixes.length > 0) {
            fitBasemap(map, latestFixes);
            state.hasFitted = true;
          }
          if (live) {
            live.setBasemapReady(true);
            syncLiveMap(latest, {
              follow: live.getFollow(),
              reducedMotion: live.isReducedMotion(),
            });
            const selected = typeof live.getSelectedFixId === "function" ? live.getSelectedFixId() : 0;
            if (Number(selected) > 0) highlightFix(selected);
          }
          if (statusNode) {
            statusNode.textContent = "OpenFreeMap basemap loaded. External style, tile, glyph and sprite requests reveal your IP address and viewed map area to OpenFreeMap. The offline plot remains usable.";
          }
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
        const message = event && event.error && event.error.message
          ? event.error.message
          : String(event && event.error || event);
        state.mapError = message;
        if (state.mapReady) {
          if (statusNode) {
            statusNode.textContent = "Basemap tile request failed; loaded map remains usable and offline plot remains available: " + message;
          }
          return;
        }
        reportBasemapUnavailable(message);
      });
      window.addEventListener("resize", function () {
        if (state.map === map) map.resize();
      });
    }).catch(function (error) {
      reportBasemapUnavailable(error);
    });
  }

  if (loadButton) {
    loadButton.addEventListener("click", startMap);
  }
  if (live && typeof live.subscribe === "function") {
    live.subscribe(function (current, options) {
      syncLiveMap(current, options);
    });
  }
})();
