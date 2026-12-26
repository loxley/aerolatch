import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { after, test } from "node:test";

if (typeof WebSocket !== "function" || typeof fetch !== "function") {
  throw new Error(
    "trackweb browser tests require Node.js 22+ with built-in WebSocket and fetch globals; " +
    `this runtime is ${process.version}. Install a current Node.js release or rerun with built-in WebSocket support.`
  );
}

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const tempRoot = mkdtempSync(path.join(tmpdir(), "aerolatch-trackweb-browser-"));
const styleURL = "https://tiles.openfreemap.org/styles/liberty";
const blankStyle = JSON.stringify({ version: 8, sources: {}, layers: [] });

after(() => {
  rmSync(tempRoot, { recursive: true, force: true });
});

function findBrowser() {
  const configured = process.env.AEROLATCH_CHROME || process.env.CHROME_PATH;
  const candidates = configured
    ? [configured]
    : ["chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"];
  for (const candidate of candidates) {
    const result = spawnSync(candidate, ["--version"], { encoding: "utf8", timeout: 10000 });
    if (!result.error && result.status === 0) {
      return { command: candidate, version: (result.stdout || result.stderr).trim() };
    }
  }
  throw new Error(
    "No Chromium/Chrome executable found for trackweb browser tests. " +
    "Install Chromium or Google Chrome, or set AEROLATCH_CHROME to the browser executable path. " +
    `Checked: ${candidates.join(", ")}`
  );
}

const browserInfo = findBrowser();

function cliBinary() {
  const configured = process.env.AEROLATCH_BIN || process.env.AEROLATCH_CLI;
  if (!configured) {
    throw new Error(
      "Set AEROLATCH_BIN to a built aerolatch CLI binary before running the browser suite. " +
      "Example: go build -o /tmp/aerolatch-browser . && AEROLATCH_BIN=/tmp/aerolatch-browser node --test scripts/trackweb_browser.test.mjs"
    );
  }
  const resolved = path.resolve(configured);
  if (!existsSync(resolved)) {
    throw new Error(`AEROLATCH_BIN does not exist: ${resolved}`);
  }
  return resolved;
}

function iso(ms) {
  return new Date(ms).toISOString().replace(".000Z", "Z");
}

function calculatedMeasurement(value, unit, atMs) {
  return {
    value: value,
    unit: unit,
    window_start: iso(atMs - 1000),
    window_end: iso(atMs),
    samples: 3,
    method: "fixture",
  };
}

function aircraftSnapshot(options) {
  const aircraft = {
    hex: options.hex || "abc001",
    callsign: options.callsign === undefined ? "TEST123" : options.callsign,
    registration: options.registration === undefined ? "SE-TST" : options.registration,
    latitude: options.lat,
    longitude: options.lon,
    position_updated: iso(options.fixMs),
    last_contact: iso(options.fixMs),
  };
  if (options.alt !== undefined && options.alt !== null) aircraft.altitude_ft = options.alt;
  if (options.speed !== undefined && options.speed !== null) aircraft.ground_speed_kt = options.speed;
  if (options.heading !== undefined && options.heading !== null) aircraft.ground_track_deg = options.heading;
  if (options.calculated) {
    aircraft.calculated = options.calculated;
  }
  return aircraft;
}

function trackSnapshot(options) {
  const snapshot = {
    checked_at: iso(options.checkedMs),
    query: options.query || "D85373",
    callsign: options.callsign === undefined ? "TEST123" : options.callsign,
    source: options.provider || "ADSB.fi",
    status: "visible",
    aircraft: options.aircraft ? [aircraftSnapshot(options.aircraft)] : [],
  };
  if (options.callsign === "") delete snapshot.callsign;
  return snapshot;
}

function writeTrackFixture(fileName, options) {
  const dir = path.join(tempRoot, options.name);
  mkdirSync(dir, { recursive: true });
  const file = path.join(dir, fileName);
  const lines = [JSON.stringify({
    kind: "header",
    schema: "aerolatch.track/v1",
    created_at: iso(options.startMs),
    provider: options.provider || "ADSB.fi",
    interval: options.interval || "10s",
    query: options.query || "D85373",
    callsign: options.callsign === undefined ? "TEST123" : options.callsign,
    lookup: { kind: "callsign", value: options.callsign === undefined ? "TEST123" : options.callsign },
  })];
  options.snapshots.forEach((snapshot, index) => {
    lines.push(JSON.stringify({ kind: "snapshot", seq: index + 1, snapshot: snapshot }));
  });
  lines.push(JSON.stringify({
    kind: "footer",
    snapshots: options.snapshots.length,
    last_checked_at: options.snapshots[options.snapshots.length - 1].checked_at,
    complete: true,
  }));
  writeFileSync(file, lines.join("\n") + "\n", { encoding: "utf8", mode: 0o600 });
  return file;
}

function exportHTML(input, output, basemap) {
  const args = ["replay", input, "--html", output];
  if (basemap) args.push("--basemap", basemap);
  const result = spawnSync(cliBinary(), args, { encoding: "utf8", timeout: 120000 });
  if (result.error) throw result.error;
  if (result.status !== 0) {
    throw new Error(`CLI export failed (${result.status}): ${args.join(" ")}\n${result.stderr || result.stdout}`);
  }
  return output;
}

const mainBaseMs = Date.UTC(2026, 11, 19, 12, 0, 0);
const mainSnapshots = [
  trackSnapshot({
    checkedMs: mainBaseMs,
    aircraft: { lat: 10, lon: 179.8, fixMs: mainBaseMs, alt: 8000, speed: 400, heading: 90 },
  }),
  trackSnapshot({
    checkedMs: mainBaseMs + 10000,
    aircraft: {
      lat: 10,
      lon: -179.8,
      fixMs: mainBaseMs + 10000,
      calculated: {
        ground_speed: calculatedMeasurement(420, "kt", mainBaseMs + 10000),
        ground_track: calculatedMeasurement(45, "deg", mainBaseMs + 10000),
      },
    },
  }),
  trackSnapshot({ checkedMs: mainBaseMs + 15000, aircraft: null }),
  trackSnapshot({
    checkedMs: mainBaseMs + 20000,
    aircraft: { lat: 12, lon: 170, fixMs: mainBaseMs + 20000, alt: 8200, speed: 410, heading: null },
  }),
  trackSnapshot({
    checkedMs: mainBaseMs + 30000,
    aircraft: { lat: 13, lon: 171, fixMs: mainBaseMs + 30000, alt: 8300, speed: 420, heading: 180 },
  }),
  trackSnapshot({
    checkedMs: mainBaseMs + 40000,
    aircraft: { lat: 13.5, lon: 171.5, fixMs: mainBaseMs + 25000, alt: 8400, speed: 430, heading: 270 },
  }),
  trackSnapshot({
    checkedMs: mainBaseMs + 50000,
    aircraft: { lat: 14, lon: 172, fixMs: mainBaseMs + 35000, alt: 8500, speed: 440, heading: 90 },
  }),
];

let cachedMainHTML = null;
function mainHTML() {
  if (cachedMainHTML) return cachedMainHTML;
  const input = writeTrackFixture("flight.ndjson", {
    name: "main",
    startMs: mainBaseMs,
    snapshots: mainSnapshots,
  });
  const offline = exportHTML(input, path.join(tempRoot, "main", "offline.html"));
  const map = exportHTML(input, path.join(tempRoot, "main", "map.html"), "openfreemap");
  cachedMainHTML = { offline, map, input };
  return cachedMainHTML;
}

let cachedLongHTML = null;
function longHTML() {
  if (cachedLongHTML) return cachedLongHTML;
  const count = 2500;
  const baseMs = Date.UTC(2026, 11, 20, 8, 0, 0);
  const snapshots = [];
  for (let index = 0; index < count; index++) {
    const fixMs = baseMs + index * 5000;
    snapshots.push(trackSnapshot({
      checkedMs: fixMs,
      aircraft: {
        lat: 40 + index * 0.0001,
        lon: 10 + index * 0.0001,
        fixMs: fixMs,
        alt: 9000 + (index % 100),
        speed: 430,
        heading: 90,
      },
    }));
  }
  const input = writeTrackFixture("long-flight.ndjson", {
    name: "long",
    startMs: baseMs,
    interval: "5s",
    query: "LONG123",
    callsign: "LONG123",
    snapshots,
  });
  const map = exportHTML(input, path.join(tempRoot, "long", "long-map.html"), "openfreemap");
  cachedLongHTML = { map, input, count, durationMs: (count - 1) * 5000 };
  return cachedLongHTML;
}

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

class CDPConnection {
  constructor(wsUrl) {
    this.wsUrl = wsUrl;
    this.nextID = 1;
    this.pending = new Map();
    this.listeners = new Set();
  }

  async open() {
    this.ws = new WebSocket(this.wsUrl);
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("Timed out opening CDP WebSocket")), 10000);
      this.ws.addEventListener("open", () => {
        clearTimeout(timer);
        resolve();
      }, { once: true });
      this.ws.addEventListener("error", () => {
        clearTimeout(timer);
        reject(new Error("Failed to open CDP WebSocket"));
      }, { once: true });
    });
    this.ws.addEventListener("message", (event) => {
      let message;
      try {
        message = JSON.parse(String(event.data));
      } catch (error) {
        return;
      }
      if (message.id) {
        const pending = this.pending.get(message.id);
        if (!pending) return;
        this.pending.delete(message.id);
        if (message.error) pending.reject(new Error(`${pending.method}: ${message.error.message}`));
        else pending.resolve(message.result || {});
        return;
      }
      for (const listener of Array.from(this.listeners)) {
        listener(message);
      }
    });
  }

  send(method, params = {}, sessionId) {
    const id = this.nextID++;
    const payload = { id, method, params };
    if (sessionId) payload.sessionId = sessionId;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`CDP timeout: ${method}`));
      }, 20000);
      this.pending.set(id, {
        method,
        resolve: (value) => {
          clearTimeout(timer);
          resolve(value);
        },
        reject: (error) => {
          clearTimeout(timer);
          reject(error);
        },
      });
      this.ws.send(JSON.stringify(payload));
    });
  }

  onEvent(handler) {
    this.listeners.add(handler);
    return () => this.listeners.delete(handler);
  }

  waitForEvent(sessionId, method, timeoutMs = 15000) {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        remove();
        reject(new Error(`Timed out waiting for CDP event ${method}`));
      }, timeoutMs);
      const listener = (message) => {
        if (message.sessionId === sessionId && message.method === method) {
          clearTimeout(timer);
          remove();
          resolve(message.params || {});
        }
      };
      const remove = () => this.listeners.delete(listener);
      this.listeners.add(listener);
    });
  }

  close() {
    try {
      this.ws.close();
    } catch (error) {
      // Ignore close errors during cleanup.
    }
  }
}

class ChromiumBrowser {
  constructor(command, version, process, userDataDir, cdp) {
    this.command = command;
    this.version = version;
    this.process = process;
    this.userDataDir = userDataDir;
    this.cdp = cdp;
    this.closed = false;
  }

  static async launch(options = {}) {
    const userDataDir = mkdtempSync(path.join(tmpdir(), "aerolatch-chrome-profile-"));
    const webgl = options.webgl !== false;
    const args = [
      "--headless=new",
      "--no-sandbox",
      "--disable-dev-shm-usage",
      "--disable-background-networking",
      "--disable-component-update",
      "--disable-default-apps",
      "--disable-extensions",
      "--disable-sync",
      "--metrics-recording-only",
      "--mute-audio",
      "--no-first-run",
      "--no-default-browser-check",
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      ...(webgl
        ? ["--enable-unsafe-swiftshader"]
        : ["--disable-gpu", "--disable-webgl", "--disable-webgl2", "--disable-software-rasterizer", "--disable-gpu-compositing"]),
      "about:blank",
    ];
    const child = spawn(browserInfo.command, args, { stdio: ["ignore", "ignore", "pipe"] });
    let endpoint;
    try {
      let stderr = "";
      endpoint = await new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          cleanup();
          reject(new Error(`Timed out starting ${browserInfo.command}. stderr:\n${stderr.slice(-2000)}`));
        }, 20000);
        const onData = (chunk) => {
          stderr += String(chunk);
          const match = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
          if (match) {
            cleanup();
            resolve(match[1]);
          }
        };
        const onExit = (code) => {
          cleanup();
          reject(new Error(`Browser exited before CDP was ready (code ${code}). stderr:\n${stderr.slice(-2000)}`));
        };
        const onError = (error) => {
          cleanup();
          reject(new Error(`Failed to start ${browserInfo.command}: ${error.message}`));
        };
        const cleanup = () => {
          clearTimeout(timer);
          child.stderr.off("data", onData);
          child.off("exit", onExit);
          child.off("error", onError);
        };
        child.stderr.on("data", onData);
        child.once("exit", onExit);
        child.once("error", onError);
      });
    } catch (error) {
      try { child.kill("SIGKILL"); } catch (ignored) {}
      rmSync(userDataDir, { recursive: true, force: true });
      throw error;
    }
    const cdp = new CDPConnection(endpoint);
    try {
      await cdp.open();
    } catch (error) {
      try { child.kill("SIGKILL"); } catch (ignored) {}
      rmSync(userDataDir, { recursive: true, force: true });
      throw error;
    }
    return new ChromiumBrowser(browserInfo.command, browserInfo.version, child, userDataDir, cdp);
  }

  async newPage(options = {}) {
    const target = await this.cdp.send("Target.createTarget", { url: "about:blank" });
    const attached = await this.cdp.send("Target.attachToTarget", { targetId: target.targetId, flatten: true });
    const page = new Page(this, target.targetId, attached.sessionId, options);
    await page.initialize();
    return page;
  }

  async close() {
    if (this.closed) return;
    this.closed = true;
    try {
      await this.cdp.send("Browser.close");
    } catch (error) {
      // Browser may already have closed.
    }
    this.cdp.close();
    if (this.process && this.process.exitCode === null) {
      await Promise.race([
        new Promise((resolve) => this.process.once("exit", resolve)),
        delay(1500),
      ]);
    }
    if (this.process && this.process.exitCode === null) {
      try { this.process.kill("SIGKILL"); } catch (error) {}
    }
    rmSync(this.userDataDir, { recursive: true, force: true });
  }
}

class Page {
  constructor(browser, targetId, sessionId, options) {
    this.browser = browser;
    this.targetId = targetId;
    this.sessionId = sessionId;
    this.options = options;
    this.errors = [];
    this.consoleErrors = [];
    this.logErrors = [];
    this.externalUrls = new Set();
    this.blockedExternalUrls = [];
    this.mockedExternalUrls = [];
    this.closed = false;
  }

  send(method, params = {}) {
    return this.browser.cdp.send(method, params, this.sessionId);
  }

  async initialize() {
    const eventHandler = (message) => {
      if (message.sessionId !== this.sessionId) return;
      if (message.method === "Runtime.exceptionThrown") {
        const details = message.params.exceptionDetails || {};
        const text = (details.exception && details.exception.description) || details.text || "Uncaught exception";
        this.errors.push(text);
      } else if (message.method === "Runtime.consoleAPICalled") {
        if (message.params.type === "error") {
          const text = (message.params.args || []).map((arg) => arg.value ?? arg.description ?? "").join(" ");
          this.consoleErrors.push(text);
        }
      } else if (message.method === "Log.entryAdded") {
        const entry = message.params.entry || {};
        if (entry.level === "error") this.logErrors.push(`${entry.source || "log"}: ${entry.text || ""}`);
      } else if (message.method === "Network.requestWillBeSent") {
        const url = message.params.request && message.params.request.url || "";
        if (/^https?:\/\//i.test(url)) this.externalUrls.add(url);
      } else if (message.method === "Fetch.requestPaused") {
        this.handleFetchPaused(message.params).catch((error) => {
          this.errors.push(`Fetch interception error: ${error.message}`);
        });
      }
    };
    this.browser.cdp.onEvent(eventHandler);
    await this.send("Page.enable");
    await this.send("Runtime.enable");
    await this.send("Log.enable");
    await this.send("Network.enable");
    await this.send("Fetch.enable", {
      patterns: [{ urlPattern: "http://*" }, { urlPattern: "https://*" }],
    });
    if (this.options.reducedMotion) {
      await this.send("Emulation.setEmulatedMedia", {
        features: [{ name: "prefers-reduced-motion", value: "reduce" }],
      });
    }
    const viewport = this.options.viewport || { width: 1280, height: 900, mobile: false };
    await this.setViewport(viewport);
  }

  async setViewport(viewport) {
    await this.send("Emulation.setDeviceMetricsOverride", {
      width: viewport.width,
      height: viewport.height,
      deviceScaleFactor: viewport.deviceScaleFactor || 1,
      mobile: viewport.mobile === true,
    });
  }

  async handleFetchPaused(event) {
    const url = event.request.url;
    if (/^https?:\/\//i.test(url)) this.externalUrls.add(url);
    const rule = this.options.externalHandler ? this.options.externalHandler(url) : null;
    if (rule && rule.mockBody !== undefined) {
      this.mockedExternalUrls.push(url);
      await this.send("Fetch.fulfillRequest", {
        requestId: event.requestId,
        responseCode: 200,
        responseHeaders: [
          { name: "Content-Type", value: "application/json" },
          { name: "Access-Control-Allow-Origin", value: "*" },
        ],
        body: Buffer.from(rule.mockBody, "utf8").toString("base64"),
      });
      return;
    }
    this.blockedExternalUrls.push(url);
    await this.send("Fetch.failRequest", {
      requestId: event.requestId,
      errorReason: "BlockedByClient",
    });
  }

  async navigate(url, timeoutMs = 20000) {
    const loaded = this.browser.cdp.waitForEvent(this.sessionId, "Page.loadEventFired", timeoutMs);
    await this.send("Page.navigate", { url });
    await loaded;
  }

  async evaluate(expression, options = {}) {
    const result = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: options.awaitPromise === true,
      returnByValue: options.returnByValue !== false,
      userGesture: true,
    });
    if (result.exceptionDetails) {
      const details = result.exceptionDetails;
      const description = (details.exception && details.exception.description) || details.text || "evaluation failed";
      throw new Error(`Page evaluation failed: ${description}\nExpression: ${expression}`);
    }
    return result.result ? result.result.value : undefined;
  }

  async waitFor(expression, options = {}) {
    const timeoutMs = options.timeoutMs || 5000;
    const deadline = Date.now() + timeoutMs;
    let lastValue;
    while (Date.now() < deadline) {
      try {
        lastValue = await this.evaluate(`Boolean(${expression})`);
      } catch (error) {
        lastValue = false;
      }
      if (lastValue === true) return true;
      await delay(options.intervalMs || 25);
    }
    throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${options.description || expression}`);
  }

  async waitFrames(count = 2) {
    await this.evaluate(
      `new Promise((resolve) => {
        let remaining = ${Math.max(1, count)};
        const step = () => {
          remaining -= 1;
          if (remaining <= 0) resolve(true);
          else requestAnimationFrame(step);
        };
        requestAnimationFrame(step);
      })`,
      { awaitPromise: true }
    );
  }

  async pressKey(key) {
    const definitions = {
      " ": { key: " ", code: "Space", vk: 32, text: " " },
      "r": { key: "r", code: "KeyR", vk: 82, text: "r" },
      "R": { key: "R", code: "KeyR", vk: 82, text: "R" },
      "2": { key: "2", code: "Digit2", vk: 50, text: "2" },
      "Enter": { key: "Enter", code: "Enter", vk: 13, text: "\r" },
      "Home": { key: "Home", code: "Home", vk: 36 },
      "End": { key: "End", code: "End", vk: 35 },
      "ArrowLeft": { key: "ArrowLeft", code: "ArrowLeft", vk: 37 },
      "ArrowRight": { key: "ArrowRight", code: "ArrowRight", vk: 39 },
      "ArrowDown": { key: "ArrowDown", code: "ArrowDown", vk: 40 },
      "ArrowUp": { key: "ArrowUp", code: "ArrowUp", vk: 38 },
    };
    const definition = definitions[key];
    if (!definition) throw new Error(`Unsupported test key: ${key}`);
    const params = {
      key: definition.key,
      code: definition.code,
      windowsVirtualKeyCode: definition.vk,
      nativeVirtualKeyCode: definition.vk,
    };
    if (definition.text !== undefined) params.text = definition.text;
    await this.send("Input.dispatchKeyEvent", { type: "keyDown", ...params });
    await this.send("Input.dispatchKeyEvent", { type: "keyUp", ...params });
  }

  async screenshot(name) {
    const directory = process.env.AEROLATCH_SCREENSHOT_DIR;
    if (!directory) return null;
    const dir = path.resolve(directory);
    mkdirSync(dir, { recursive: true });
    const result = await this.send("Page.captureScreenshot", { format: "png", fromSurface: true });
    const file = path.join(dir, name.endsWith(".png") ? name : `${name}.png`);
    writeFileSync(file, Buffer.from(result.data, "base64"));
    return file;
  }

  async close() {
    if (this.closed) return;
    this.closed = true;
    try {
      await this.send("Target.closeTarget", { targetId: this.targetId });
    } catch (error) {
      // Ignore close errors during cleanup.
    }
  }
}

function assertNoPageErrors(page, label, options = {}) {
  assert.deepEqual(page.errors, [], `${label}: uncaught page errors`);
  if (!options.allowConsoleErrors) {
    assert.deepEqual(page.consoleErrors, [], `${label}: console errors`);
    assert.deepEqual(page.logErrors, [], `${label}: log errors`);
  }
}

async function openOffline(browser, options = {}) {
  const page = await browser.newPage(options);
  await page.navigate(pathToFileURL(mainHTML().offline).href);
  await page.waitFor("window.__aerolatchPlayback && window.__aerolatchPlayback.getTimeline().duration_ms === 40000", {
    description: "offline playback API ready",
  });
  return page;
}

async function openMap(browser, html, options = {}) {
  const page = await browser.newPage(options);
  await page.navigate(pathToFileURL(html).href);
  await page.waitFor("window.__aerolatchPlayback && window.__trackHTMLMap", {
    description: "map playback API ready",
  });
  return page;
}

async function getState(page) {
  return page.evaluate(`(() => {
    const playback = window.__aerolatchPlayback;
    return {
      player: playback.getPlayerState(),
      snapshot: playback.getSnapshot(),
      route: playback.getRouteState(),
      reducedMotion: playback.isReducedMotion(),
    };
  })()`);
}

async function scrub(page, ms) {
  return page.evaluate(`(() => {
    const input = document.getElementById("playback-timeline");
    input.value = String(${ms});
    input.dispatchEvent(new Event("input", { bubbles: true }));
    return window.__aerolatchPlayback.getPlayerState();
  })()`);
}

async function selectValue(page, id, value) {
  return page.evaluate(`(() => {
    const select = document.getElementById(${JSON.stringify(id)});
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event("change", { bubbles: true }));
    return window.__aerolatchPlayback.getPlayerState();
  })()`);
}

async function clickID(page, id) {
  return page.evaluate(`(() => {
    const element = document.getElementById(${JSON.stringify(id)});
    if (!element) throw new Error(${JSON.stringify(`missing element ${id}`)});
    element.click();
    return true;
  })()`);
}

async function textOf(page, selector) {
  return page.evaluate(`document.querySelector(${JSON.stringify(selector)}).textContent`);
}

async function focusSelector(page, selector) {
  return page.evaluate(`(() => {
    const element = document.querySelector(${JSON.stringify(selector)});
    if (!element) throw new Error(${JSON.stringify(`missing selector ${selector}`)});
    element.focus();
    return document.activeElement === element;
  })()`);
}

function mockedStyleHandler(url) {
  if (url === styleURL) return { mockBody: blankStyle };
  return null;
}

test("offline viewer loads offline and supports playback, interpolation, gaps, discontinuities, route modes and mobile layout", { timeout: 60000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openOffline(browser);
    assertNoPageErrors(page, "offline initial load");
    assert.equal(page.externalUrls.size, 0, "offline viewer must not make external requests");
    assert.equal(page.consoleErrors.length, 0);

    let state = await getState(page);
    assert.equal(state.player.playing, false, "initial state must be paused");
    assert.equal(state.player.playhead_ms, 0, "initial state must be at first fix");
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.fix_index, 0);
    assert.equal(state.snapshot.info.callsign, "TEST123");
    assert.equal(state.snapshot.info.registration, "SE-TST");
    assert.equal(state.snapshot.info.hex, "abc001");
    assert.equal(state.snapshot.info.altitude_text, "8000 ft");
    assert.equal(state.snapshot.info.speed_text, "400 kt");
    assert.equal(state.snapshot.info.heading_text, "90°");
    assert.equal(state.snapshot.info.recorded_fix_time_utc, "2026-12-19T12:00:00Z");
    assert.equal(await page.evaluate("document.getElementById('playback-play').disabled"), false);
    assert.equal(await page.evaluate("document.getElementById('playback-pause').disabled"), true);
    assert.equal(await page.evaluate("document.getElementById('playback-follow-note').textContent.includes('Camera follow is unavailable in the offline SVG overview')"), true);
    assert.equal(await page.evaluate("document.getElementById('playback-reduced-motion-note').hidden"), true);
    const hiddenDetails = await page.evaluate(`(() => {
      const node = document.getElementById("fix-details-values");
      return { hidden: node.hidden, display: getComputedStyle(node).display };
    })()`);
    assert.equal(hiddenDetails.hidden, true, "fix details must start hidden");
    assert.equal(hiddenDetails.display, "none", "hidden fix details must not render in offline exports");

    const speedOptions = await page.evaluate("Array.from(document.querySelectorAll('#playback-speed option')).map((option) => option.value)");
    assert.deepEqual(speedOptions, ["1", "2", "5", "10", "30"]);

    // Play, pause, restart, and ensure pausing stops advancement.
    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playing === true", { description: "playing" });
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playhead_ms > 30", { description: "playback advances" });
    await clickID(page, "playback-pause");
    const pausedState = await getState(page);
    assert.equal(pausedState.player.playing, false);
    const pausedAt = pausedState.player.playhead_ms;
    assert.ok(pausedAt > 0);
    await page.waitFrames(3);
    assert.equal((await getState(page)).player.playhead_ms, pausedAt, "pause must stop playhead movement");
    await clickID(page, "playback-restart");
    state = await getState(page);
    assert.equal(state.player.playing, false);
    assert.equal(state.player.playhead_ms, 0);

    // All exposed speed choices select cleanly and update state.
    for (const speed of ["1", "2", "5", "10", "30"]) {
      await selectValue(page, "playback-speed", speed);
      state = await getState(page);
      assert.equal(state.player.speed, Number(speed));
      assert.equal(await page.evaluate("document.getElementById('playback-speed').value"), speed);
    }
    await selectValue(page, "playback-speed", "30");
    await scrub(page, 0);
    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playhead_ms >= 1000", {
      description: "30x playback advances",
      timeoutMs: 3000,
    });
    await clickID(page, "playback-pause");
    await selectValue(page, "playback-speed", "1");

    // Scrubbing auto-pauses and exposes gap state with hidden marker.
    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playing === true", { description: "playing before scrub" });
    await scrub(page, 15000);
    state = await getState(page);
    assert.equal(state.player.playing, false, "scrub must auto-pause");
    assert.equal(state.player.playhead_ms, 15000);
    assert.equal(state.snapshot.state, "gap");
    assert.equal(state.snapshot.marker_visible, false);
    assert.equal(await page.evaluate("document.getElementById('playback-marker').style.display"), "none");
    assert.match(await textOf(page, "#playback-status"), /No current fix — gap \(missing valid fix\)/);
    assert.match(await textOf(page, "#playback-position-state"), /No current fix — gap/);
    assert.match(await textOf(page, "#playback-time"), /playback\/display time \(UTC\).*unavailable \(gap\)/);
    assert.equal(await textOf(page, "#playback-aircraft-callsign"), "unavailable");
    const gapSegments = await page.evaluate("Array.from(document.querySelectorAll('polyline.track-line')).map((node) => node.style.visibility)");
    assert.equal(gapSegments[0], "visible");
    assert.equal(gapSegments[1], "hidden");

    // Deterministic keyboard shortcuts on the page body.
    await page.evaluate("document.activeElement && document.activeElement.blur()");
    await page.pressKey(" ");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playing === true", { description: "Space starts playback" });
    await page.pressKey(" ");
    state = await getState(page);
    assert.equal(state.player.playing, false, "Space toggles pause");
    await page.pressKey("r");
    state = await getState(page);
    assert.equal(state.player.playhead_ms, 0, "R restarts from first fix");
    assert.equal(state.player.playing, false, "R pauses at start");
    await page.pressKey("End");
    assert.equal((await getState(page)).player.playhead_ms, 40000);
    await page.pressKey("Home");
    assert.equal((await getState(page)).player.playhead_ms, 0);
    await page.pressKey("ArrowRight");
    assert.equal((await getState(page)).player.playhead_ms, 10000);
    await page.pressKey("ArrowRight");
    assert.equal((await getState(page)).player.playhead_ms, 20000);
    await page.pressKey("ArrowLeft");
    assert.equal((await getState(page)).player.playhead_ms, 10000);

    // Antimeridian interpolation, marker rotation, info panel and UTC labels.
    await scrub(page, 5000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "interpolated");
    assert.equal(state.snapshot.interpolated, true);
    assert.equal(state.snapshot.from_fix_index, 0);
    assert.equal(state.snapshot.to_fix_index, 1);
    assert.equal(state.snapshot.position.lat, 10);
    assert.ok(Math.abs(state.snapshot.position.lon) >= 179.999, "interpolation must cross the antimeridian shortest arc");
    assert.equal(await textOf(page, "#playback-position-state"), "Interpolated between recorded fixes 1 and 2");
    assert.match(await textOf(page, "#playback-status"), /Interpolated position between recorded fix 1/);
    assert.equal(await textOf(page, "#playback-aircraft-position"), "10.00000, 180.00000");
    assert.equal(await textOf(page, "#playback-aircraft-time"), "2026-12-19T12:00:00Z");
    const playbackTimeText = await textOf(page, "#playback-time");
    assert.match(playbackTimeText, /playback\/display time \(UTC, interpolated\) 2026-12-19T12:00:05Z/);
    assert.doesNotMatch(playbackTimeText, /recorded time \(UTC\)/);
    const marker = await page.evaluate(`(() => {
      const node = document.getElementById("playback-marker");
      return { transform: node.getAttribute("transform"), heading: node.getAttribute("data-heading"), neutral: node.classList.contains("neutral") };
    })()`);
    assert.match(marker.transform, /translate\(/);
    assert.match(marker.transform, /rotate\(90\)/);
    assert.equal(marker.heading, "90");
    assert.equal(marker.neutral, false);

    // Calculated heading/speed markers and neutral missing heading.
    await scrub(page, 10000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.heading.calculated, true);
    assert.equal(await textOf(page, "#playback-aircraft-heading"), "~45°");
    assert.equal(await textOf(page, "#playback-aircraft-speed"), "~420 kt");
    assert.equal(await textOf(page, "#playback-aircraft-altitude"), "unavailable");
    assert.equal(await textOf(page, "#playback-aircraft-time"), "2026-12-19T12:00:10Z");
    const calcMarker = await page.evaluate(`(() => {
      const node = document.getElementById("playback-marker");
      return { heading: node.getAttribute("data-heading"), neutral: node.classList.contains("neutral") };
    })()`);
    assert.equal(calcMarker.heading, "45");
    assert.equal(calcMarker.neutral, false);
    await scrub(page, 20000);
    state = await getState(page);
    assert.equal(state.snapshot.fix_index, 2);
    assert.equal(state.snapshot.heading.neutral, true);
    assert.equal(await textOf(page, "#playback-aircraft-heading"), "unavailable");
    const neutralMarker = await page.evaluate(`(() => {
      const node = document.getElementById("playback-marker");
      return { transform: node.getAttribute("transform"), heading: node.getAttribute("data-heading"), neutral: node.classList.contains("neutral") };
    })()`);
    assert.equal(neutralMarker.heading, "none");
    assert.equal(neutralMarker.neutral, true);
    assert.doesNotMatch(neutralMarker.transform, /rotate\(/);

    // Non-positive timestamp discontinuity remains monotonic and explicit.
    await scrub(page, 30000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "discontinuity");
    assert.equal(state.snapshot.discontinuity.reason, "non_positive_interval");
    assert.equal(state.snapshot.fix_index, 4);
    assert.match(await textOf(page, "#playback-status"), /playback remains monotonic/);
    assert.equal(await textOf(page, "#playback-position-state"), "Discontinuity — playback remains monotonic");
    assert.equal(await page.evaluate("document.getElementById('playback-marker').style.display"), "");
    await scrub(page, 30001);
    state = await getState(page);
    assert.equal(state.snapshot.state, "interpolated");
    assert.equal(state.snapshot.from_fix_index, 4);

    // Progressive trail versus complete recorded route.
    await scrub(page, 5000);
    let segmentStyles = await page.evaluate(`Array.from(document.querySelectorAll("polyline.track-line")).map((node) => ({
      index: Number(node.getAttribute("data-segment")),
      visibility: node.style.visibility,
      dasharray: node.style.strokeDasharray,
      dashoffset: node.style.strokeDashoffset,
    }))`);
    assert.equal(segmentStyles[0].visibility, "visible");
    assert.notEqual(segmentStyles[0].dasharray, "");
    assert.ok(Number(segmentStyles[0].dashoffset) > 0);
    assert.equal(segmentStyles[1].visibility, "hidden");
    assert.equal(segmentStyles[2].visibility, "hidden");
    await selectValue(page, "playback-route-mode", "complete");
    state = await getState(page);
    assert.equal(state.route.mode, "complete");
    assert.match(await textOf(page, "#playback-route-status"), /Complete recorded route/);
    segmentStyles = await page.evaluate(`Array.from(document.querySelectorAll("polyline.track-line")).map((node) => ({
      visibility: node.style.visibility,
      dasharray: node.style.strokeDasharray,
      dashoffset: node.style.strokeDashoffset,
    }))`);
    assert.ok(segmentStyles.every((item) => item.visibility === "visible"));
    assert.ok(segmentStyles.every((item) => item.dasharray === "" && item.dashoffset === ""));
    await selectValue(page, "playback-route-mode", "progressive");
    state = await getState(page);
    assert.equal(state.route.mode, "progressive");
    assert.match(await textOf(page, "#playback-route-status"), /Progressive trail/);

    // Optional screenshots of desktop playback and narrow mobile layout.
    const desktopScreenshot = await page.screenshot("trackweb-desktop-playback.png");
    if (desktopScreenshot) t.diagnostic(`screenshot: ${desktopScreenshot}`);
    await scrub(page, 35000);
    const desktopTailScreenshot = await page.screenshot("trackweb-desktop-tail.png");
    if (desktopTailScreenshot) t.diagnostic(`screenshot: ${desktopTailScreenshot}`);

    await page.setViewport({ width: 390, height: 844, mobile: true, deviceScaleFactor: 1 });
    await page.waitFrames(2);
    const overflow = await page.evaluate(`(() => ({
      innerWidth: window.innerWidth,
      documentWidth: document.documentElement.scrollWidth,
      bodyWidth: document.body.scrollWidth,
    }))()`);
    assert.ok(overflow.documentWidth <= overflow.innerWidth + 1, `desktop-to-mobile horizontal overflow: ${JSON.stringify(overflow)}`);
    assert.ok(overflow.bodyWidth <= overflow.innerWidth + 1, `body horizontal overflow: ${JSON.stringify(overflow)}`);
    const mobileScreenshot = await page.screenshot("trackweb-mobile-layout.png");
    if (mobileScreenshot) t.diagnostic(`screenshot: ${mobileScreenshot}`);

    assert.equal(page.externalUrls.size, 0, "offline viewer made external request(s)");
    assertNoPageErrors(page, "offline full scenario");
    t.diagnostic(`browser=${browserInfo.version}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("keyboard shortcuts preserve interactive focus, native controls, summary toggling and fix marker selection", { timeout: 45000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openOffline(browser);
    await scrub(page, 5000);

    // Focusable SVG fix marker: Space and Enter select it without toggling playback.
    let focused = await focusSelector(page, 'circle.point[data-fix-id="2"]');
    assert.equal(focused, true);
    await page.pressKey(" ");
    let state = await getState(page);
    assert.equal(state.player.playing, false, "Space on fix marker must not start playback");
    assert.equal(state.player.playhead_ms, 5000, "Space on fix marker must not scrub");
    assert.equal(await page.evaluate("document.getElementById('fix-details-values').hidden"), false);
    assert.equal(await page.evaluate("getComputedStyle(document.getElementById('fix-details-values')).display"), "grid");
    assert.equal(await textOf(page, "#fix-detail-number"), "2");
    await page.pressKey("r");
    assert.equal((await getState(page)).player.playhead_ms, 5000, "R on fix marker must not restart playback");
    focused = await focusSelector(page, 'circle.point[data-fix-id="3"]');
    assert.equal(focused, true);
    await page.pressKey("Enter");
    state = await getState(page);
    assert.equal(state.player.playing, false);
    assert.equal(state.player.playhead_ms, 5000);
    assert.equal(await textOf(page, "#fix-detail-number"), "3");

    // Summary: Space toggles details natively and does not toggle playback or shortcuts.
    focused = await focusSelector(page, "#playback-shortcuts summary");
    assert.equal(focused, true);
    assert.equal(await page.evaluate("document.getElementById('playback-shortcuts').open"), false);
    await page.pressKey(" ");
    state = await getState(page);
    assert.equal(await page.evaluate("document.getElementById('playback-shortcuts').open"), true, "Space on summary must toggle details");
    assert.equal(state.player.playing, false, "Space on summary must not start playback");
    assert.equal(state.player.playhead_ms, 5000);
    await page.pressKey("r");
    assert.equal((await getState(page)).player.playhead_ms, 5000, "R on summary must not restart playback");

    // Native range control: arrow keys move the range natively, not to the next recorded fix.
    focused = await focusSelector(page, "#playback-timeline");
    assert.equal(focused, true);
    await page.pressKey("ArrowRight");
    state = await getState(page);
    assert.equal(await page.evaluate("document.getElementById('playback-timeline').value"), "5001");
    assert.equal(state.player.playhead_ms, 5001);
    assert.equal(state.player.playing, false);

    // Native select control: ArrowDown changes the selection natively; Space/R/Home do not hijack playback.
    await scrub(page, 5000);
    focused = await focusSelector(page, "#playback-speed");
    assert.equal(focused, true);
    await page.pressKey("ArrowDown");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().speed === 2", {
      description: "native select ArrowDown changes speed",
      timeoutMs: 1500,
    });
    assert.equal(await page.evaluate("document.getElementById('playback-speed').value"), "2");
    await selectValue(page, "playback-speed", "1");
    focused = await focusSelector(page, "#playback-speed");
    assert.equal(focused, true);
    await page.pressKey(" ");
    state = await getState(page);
    assert.equal(state.player.playing, false, "Space on select must not toggle playback");
    assert.equal(state.player.playhead_ms, 5000);
    await page.pressKey("r");
    assert.equal((await getState(page)).player.playhead_ms, 5000, "R on select must not restart playback");
    await page.pressKey("Home");
    assert.equal((await getState(page)).player.playhead_ms, 5000, "Home on select must not scrub");

    // Native button: Space activates the button's own click behavior, not global playback.
    await page.evaluate(`(() => {
      window.__testButtonClicks = 0;
      const button = document.createElement("button");
      button.type = "button";
      button.id = "test-native-button";
      button.textContent = "Native test button";
      button.addEventListener("click", () => { window.__testButtonClicks += 1; });
      document.body.appendChild(button);
    })()`);
    focused = await focusSelector(page, "#test-native-button");
    assert.equal(focused, true);
    await page.pressKey(" ");
    state = await getState(page);
    assert.equal(await page.evaluate("window.__testButtonClicks"), 1, "Space on button must trigger native click");
    assert.equal(state.player.playing, false, "Space on button must not toggle playback");
    assert.equal(state.player.playhead_ms, 5000);

    // Existing Restart button also keeps native activation while R is suppressed.
    focused = await focusSelector(page, "#playback-restart");
    assert.equal(focused, true);
    await page.pressKey("r");
    assert.equal((await getState(page)).player.playhead_ms, 5000, "R on button must not restart playback");
    await page.pressKey(" ");
    state = await getState(page);
    assert.equal(state.player.playhead_ms, 0, "Space on Restart activates its native click");
    assert.equal(state.player.playing, false);

    // Link, contenteditable and role=button elements also suppress global shortcuts.
    await scrub(page, 5000);
    await page.evaluate(`(() => {
      const link = document.createElement("a");
      link.href = "#shortcut-test";
      link.id = "test-link";
      link.textContent = "test link";
      link.tabIndex = 0;
      link.addEventListener("click", (event) => event.preventDefault());
      document.body.appendChild(link);
      const editable = document.createElement("div");
      editable.id = "test-editable";
      editable.contentEditable = "true";
      editable.tabIndex = 0;
      editable.textContent = "editing";
      document.body.appendChild(editable);
      const roleButton = document.createElement("div");
      roleButton.id = "test-role-button";
      roleButton.setAttribute("role", "button");
      roleButton.tabIndex = 0;
      roleButton.textContent = "role button";
      document.body.appendChild(roleButton);
    })()`);
    for (const selector of ["#test-link", "#test-editable", "#test-role-button"]) {
      assert.equal(await focusSelector(page, selector), true, `focus ${selector}`);
      await page.pressKey(" ");
      await page.pressKey("r");
      state = await getState(page);
      assert.equal(state.player.playing, false, `Space on ${selector} must not toggle playback`);
      assert.equal(state.player.playhead_ms, 5000, `R/Space on ${selector} must not restart playback`);
    }
    assert.match(await textOf(page, "#test-editable"), /r/, "contenteditable must receive native typed input");

    assert.equal(page.externalUrls.size, 0);
    assertNoPageErrors(page, "keyboard focus scenario");
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("natural completion replay starts fresh without an idle-time jump", { timeout: 45000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openOffline(browser);
    await selectValue(page, "playback-speed", "30");
    await scrub(page, 39700);
    assert.equal((await getState(page)).player.playing, false);
    await clickID(page, "playback-play");
    await page.waitFor(
      "window.__aerolatchPlayback.getPlayerState().playing === false && window.__aerolatchPlayback.getPlayerState().playhead_ms === 40000",
      { description: "playback finishes naturally", timeoutMs: 3000 }
    );
    await delay(700);
    await clickID(page, "playback-play");
    await page.waitFor(
      "window.__aerolatchPlayback.getPlayerState().playing === true && window.__aerolatchPlayback.getPlayerState().playhead_ms > 0",
      { description: "replay starts advancing", timeoutMs: 1500 }
    );
    let state = await getState(page);
    assert.equal(state.player.playing, true, "replay after natural completion must be playing");
    assert.ok(state.player.playhead_ms > 0);
    assert.ok(state.player.playhead_ms < 5000, `replay jumped to ${state.player.playhead_ms}ms after idle time`);
    await page.waitFrames(2);
    state = await getState(page);
    assert.equal(state.player.playing, true, "replay must not immediately end after natural completion");
    assert.ok(state.player.playhead_ms < 5000);
    assert.equal(page.externalUrls.size, 0);
    assertNoPageErrors(page, "natural completion replay");
    t.diagnostic(`browser=${browserInfo.version}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("reduced motion disables autoplay, interpolation and transitions while stepping recorded fixes", { timeout: 45000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openOffline(browser, { reducedMotion: true });
    await page.waitFrames(2);
    let state = await getState(page);
    assert.equal(state.reducedMotion, true);
    assert.equal(state.player.playing, false, "reduced motion must not autoplay");
    assert.equal(state.player.playhead_ms, 0);
    assert.equal(await page.evaluate("window.matchMedia('(prefers-reduced-motion: reduce)').matches"), true);
    assert.equal(await page.evaluate("document.getElementById('playback-reduced-motion-note').hidden"), false);
    assert.equal(await page.evaluate("document.documentElement.classList.contains('reduced-motion')"), true);
    const transitionDuration = await page.evaluate(`(() => {
      const probe = document.createElement("div");
      probe.style.transition = "opacity 2s linear";
      probe.style.animation = "probe 2s linear";
      document.body.appendChild(probe);
      const style = getComputedStyle(probe);
      const result = { duration: style.transitionDuration, animation: style.animationName };
      probe.remove();
      return result;
    })()`);
    assert.equal(transitionDuration.duration, "0s", "reduced motion must disable CSS transitions");
    assert.equal(transitionDuration.animation, "none", "reduced motion must disable CSS animations");

    await scrub(page, 5000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.interpolated, false);
    assert.equal(state.snapshot.reduced_motion_step, true);
    assert.equal(state.snapshot.fix_index, 0);
    assert.equal(state.snapshot.position.lat, 10);
    assert.equal(state.snapshot.position.lon, 179.8);
    assert.match(await textOf(page, "#playback-position-state"), /Reduced motion — discrete recorded fix 1/);
    assert.match(await textOf(page, "#playback-status"), /Reduced motion: showing recorded fix 1/);
    const marker = await page.evaluate(`(() => {
      const node = document.getElementById("playback-marker");
      return { transform: node.getAttribute("transform") };
    })()`);
    const firstFixTransform = marker.transform;
    await scrub(page, 9999);
    assert.equal((await getState(page)).snapshot.fix_index, 0, "reduced motion holds recorded fix until next fix");
    assert.equal((await page.evaluate("document.getElementById('playback-marker').getAttribute('transform')")), firstFixTransform);

    await scrub(page, 35000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.interpolated, false);
    assert.equal(state.snapshot.reduced_motion_step, true);
    assert.equal(state.snapshot.fix_index, 4);
    assert.equal(state.snapshot.position.lat, 13.5);
    assert.equal(state.snapshot.position.lon, 171.5);
    assert.match(await textOf(page, "#playback-position-state"), /Reduced motion — discrete recorded fix 5/);

    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playing === true", { description: "reduced motion play" });
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playhead_ms > 35010", { description: "reduced motion advances playback" });
    await clickID(page, "playback-pause");
    state = await getState(page);
    assert.equal(state.player.playing, false);
    assert.equal(state.snapshot.interpolated, false, "reduced motion playback must not interpolate");

    assert.equal(page.externalUrls.size, 0);
    assertNoPageErrors(page, "reduced motion scenario");
    t.diagnostic(`browser=${browserInfo.version}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("basemap reports graceful WebGL-unavailable fallback while preserving offline playback and playhead", { timeout: 60000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: false });
  let page;
  try {
    page = await openMap(browser, mainHTML().map, { externalHandler: mockedStyleHandler });
    await page.waitFor("!document.getElementById('basemap-status').textContent.startsWith('OpenFreeMap basemap loaded')", { description: "map not loaded initially" });
    assert.equal(page.externalUrls.size, 0, "no external requests before basemap opt-in");

    await scrub(page, 5000);
    let state = await getState(page);
    assert.equal(state.player.playhead_ms, 5000);
    assert.equal(state.snapshot.state, "interpolated");

    await clickID(page, "load-basemap");
    await page.waitFor(
      "document.getElementById('basemap-status').textContent.startsWith('Basemap unavailable') && document.getElementById('load-basemap').disabled === false",
      { description: "graceful basemap unavailable status", timeoutMs: 12000 }
    );
    const message = await textOf(page, "#basemap-status");
    assert.match(message, /^Basemap unavailable; offline plot and fix details remain usable/);
    assert.equal(await page.evaluate("window.__trackHTMLMap.mapReady"), false);
    assert.equal(await page.evaluate("window.__trackHTMLMap.map === null"), true);
    assert.equal(await page.evaluate("document.getElementById('load-basemap').textContent"), "Retry OpenFreeMap basemap (external tile requests)");
    assert.equal(await page.evaluate("document.getElementById('load-basemap').disabled"), false);
    assert.equal(page.blockedExternalUrls.length, 0, "no external requests were allowed or blocked to the network");
    for (const url of page.externalUrls) {
      assert.equal(url, styleURL, `unexpected external URL during WebGL fallback test: ${url}`);
    }

    state = await getState(page);
    assert.equal(state.player.playhead_ms, 5000, "failed basemap load must preserve playhead");
    assert.equal(state.snapshot.state, "interpolated");
    // Offline playback remains fully usable after the map failure.
    await scrub(page, 10000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.fix_index, 1);
    assert.equal(await page.evaluate("document.getElementById('fix-details-values').hidden"), true);
    await page.evaluate("window.__aerolatchPlayback.selectFix(2)");
    assert.equal(await page.evaluate("document.getElementById('fix-details-values').hidden"), false);
    assert.equal(await textOf(page, "#fix-detail-number"), "2");
    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playing === true", { description: "offline playback after map failure" });
    await clickID(page, "playback-pause");
    assert.equal((await getState(page)).player.playing, false);

    const screenshot = await page.screenshot("trackweb-webgl-fallback.png");
    if (screenshot) t.diagnostic(`screenshot: ${screenshot}`);
    assert.deepEqual(page.errors, [], "WebGL fallback produced uncaught page errors");
    t.diagnostic(`browser=${browserInfo.version}`);
    t.diagnostic(`consoleErrors=${JSON.stringify(page.consoleErrors)} logErrors=${JSON.stringify(page.logErrors)}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("basemap synchronizes with mocked OpenFreeMap style, preserves playhead and supports incremental trail, mode toggle and camera follow", { timeout: 90000 }, async (t) => {
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openMap(browser, mainHTML().map, { externalHandler: mockedStyleHandler });
    assert.equal(page.externalUrls.size, 0, "no external requests before basemap opt-in");
    await scrub(page, 5000);
    let state = await getState(page);
    assert.equal(state.player.playhead_ms, 5000);
    assert.equal(state.snapshot.state, "interpolated");

    await clickID(page, "load-basemap");
    await page.waitFor("window.__trackHTMLMap.mapReady === true && document.getElementById('basemap-status').textContent.startsWith('OpenFreeMap basemap loaded.')", {
      description: "mocked map style loaded",
      timeoutMs: 20000,
    });
    assert.equal(page.blockedExternalUrls.length, 0, "unexpected blocked external requests in map success test");
    for (const url of page.externalUrls) {
      assert.equal(url, styleURL, `unexpected external URL in map success test: ${url}`);
    }
    assert.deepEqual(Array.from(new Set(page.mockedExternalUrls)), [styleURL]);

    state = await getState(page);
    assert.equal(state.player.playhead_ms, 5000, "map load must preserve playhead");
    assert.equal(state.snapshot.state, "interpolated");
    let metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.routeSourceBuilds, 1);
    assert.equal(metrics.routeSourceSetDataCalls, 0);
    assert.ok(metrics.completedTrailUpdates >= 1);
    assert.equal(metrics.completedTrailMode, "progressive");
    assert.equal(metrics.completedTrailLastSegment, 0);
    assert.equal(metrics.completedTrailLastFix, 0);
    assert.ok(metrics.currentTailLastCoordinateCount >= 2 && metrics.currentTailLastCoordinateCount <= 4);
    assert.ok(metrics.currentTailSetDataCalls >= 1);
    assert.equal(await page.evaluate("window.__trackHTMLMap.map.getSource('track-route') !== undefined && window.__trackHTMLMap.map.getSource('track-route-edges') !== undefined && window.__trackHTMLMap.map.getSource('track-current-tail') !== undefined"), true);
    assert.equal(await page.evaluate("window.__trackHTMLMap.map.getLayer('track-route-tail') !== undefined"), true);
    const marker = await page.evaluate(`(() => {
      const marker = window.__trackHTMLMap.mapMarker;
      const element = marker.getElement();
      const position = marker.getLngLat();
      return { visible: element.style.display !== "none", lon: position.lng, lat: position.lat, neutral: element.classList.contains("neutral") };
    })()`);
    assert.equal(marker.visible, true);
    assert.ok(Math.abs(marker.lon) >= 179.9);
    assert.equal(marker.lat, 10);
    assert.equal(marker.neutral, false);

    // Scrub to another segment/fix and verify synchronized marker/tail/filter updates.
    await scrub(page, 35000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "interpolated");
    assert.equal(state.snapshot.from_fix_index, 4);
    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.routeSourceBuilds, 1);
    assert.equal(metrics.routeSourceSetDataCalls, 0);
    assert.equal(metrics.completedTrailLastSegment, 2);
    assert.equal(metrics.completedTrailLastFix, 4);
    assert.ok(metrics.currentTailLastCoordinateCount >= 2 && metrics.currentTailLastCoordinateCount <= 4);
    let activeFilter = await page.evaluate("JSON.stringify(window.__trackHTMLMap.map.getFilter('track-route-active'))");
    assert.ok(activeFilter.includes("\"route-edge\"") && activeFilter.includes("2") && activeFilter.includes("4"));
    const markerAtTail = await page.evaluate(`(() => {
      const position = window.__trackHTMLMap.mapMarker.getLngLat();
      return { lon: position.lng, lat: position.lat };
    })()`);
    assert.ok(Math.abs(markerAtTail.lon - state.snapshot.position.lon) < 1e-6);
    assert.ok(Math.abs(markerAtTail.lat - state.snapshot.position.lat) < 1e-6);

    // Complete route mode shows static full route and hides trail/tail layers.
    await selectValue(page, "playback-route-mode", "complete");
    const completeLayers = await page.evaluate(`({
      route: window.__trackHTMLMap.map.getLayoutProperty("track-route-line", "visibility"),
      past: window.__trackHTMLMap.map.getLayoutProperty("track-route-past", "visibility"),
      active: window.__trackHTMLMap.map.getLayoutProperty("track-route-active", "visibility"),
      tail: window.__trackHTMLMap.map.getLayoutProperty("track-route-tail", "visibility"),
    })`);
    assert.deepEqual(completeLayers, { route: "visible", past: "none", active: "none", tail: "none" });
    await selectValue(page, "playback-route-mode", "progressive");
    const progressiveLayers = await page.evaluate(`({
      route: window.__trackHTMLMap.map.getLayoutProperty("track-route-line", "visibility"),
      past: window.__trackHTMLMap.map.getLayoutProperty("track-route-past", "visibility"),
      active: window.__trackHTMLMap.map.getLayoutProperty("track-route-active", "visibility"),
      tail: window.__trackHTMLMap.map.getLayoutProperty("track-route-tail", "visibility"),
    })`);
    assert.deepEqual(progressiveLayers, { route: "none", past: "visible", active: "visible", tail: "visible" });
    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.routeSourceBuilds, 1);
    assert.equal(metrics.routeSourceSetDataCalls, 0);
    assert.equal(metrics.currentTailLastCoordinateCount >= 2, true);

    // Gap hides marker/tail, discontinuity clears tail, and backward scrub restores without stale state.
    await scrub(page, 15000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "gap");
    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(await page.evaluate("window.__trackHTMLMap.mapMarker.getElement().style.display"), "none");
    assert.equal(metrics.completedTrailLastSegment, -1);
    assert.equal(metrics.currentTailLastCoordinateCount, 0);
    assert.equal(await page.evaluate("window.__trackHTMLMap.map.getLayoutProperty('track-route-active', 'visibility')"), "none");
    assert.equal(await page.evaluate("window.__trackHTMLMap.map.getLayoutProperty('track-route-tail', 'visibility')"), "none");

    await scrub(page, 30000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "discontinuity");
    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.completedTrailLastSegment, 2);
    assert.equal(metrics.completedTrailLastFix, 4);
    assert.equal(metrics.currentTailLastCoordinateCount, 0, "discontinuity must not draw a connecting tail");
    assert.equal(await page.evaluate("window.__trackHTMLMap.mapMarker.getElement().style.display"), "");

    await scrub(page, 5000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "interpolated");
    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.completedTrailLastSegment, 0);
    assert.equal(metrics.completedTrailLastFix, 0);
    assert.ok(metrics.currentTailLastCoordinateCount >= 2 && metrics.currentTailLastCoordinateCount <= 4);
    assert.equal(metrics.routeSourceBuilds, 1);
    assert.equal(metrics.routeSourceSetDataCalls, 0);
    const restoredMarker = await page.evaluate(`(() => {
      const position = window.__trackHTMLMap.mapMarker.getLngLat();
      return { lon: position.lng, lat: position.lat };
    })()`);
    assert.ok(Math.abs(restoredMarker.lon - state.snapshot.position.lon) < 1e-6);
    assert.ok(Math.abs(restoredMarker.lat - state.snapshot.position.lat) < 1e-6);

    // Camera follow normal animation, then reduced-motion instant jump.
    await page.evaluate(`(() => {
      const map = window.__trackHTMLMap.map;
      if (!window.__trackCameraCalls) {
        window.__trackCameraCalls = [];
        const originalEase = map.easeTo.bind(map);
        const originalJump = map.jumpTo.bind(map);
        map.easeTo = function (options) {
          window.__trackCameraCalls.push({ type: "ease", center: options.center ? options.center.slice() : null });
          return originalEase(options);
        };
        map.jumpTo = function (options) {
          window.__trackCameraCalls.push({ type: "jump", center: options.center ? options.center.slice() : null });
          return originalJump(options);
        };
      }
      window.__trackCameraCalls = [];
    })()`);
    await scrub(page, 35000);
    state = await getState(page);
    await page.evaluate(`(() => {
      const box = document.getElementById("playback-follow");
      box.checked = true;
      box.dispatchEvent(new Event("change", { bubbles: true }));
    })()`);
    assert.equal((await getState(page)).player.follow, true);
    const normalCameraCalls = await page.evaluate("window.__trackCameraCalls.slice()");
    assert.ok(normalCameraCalls.some((call) => call.type === "ease" && call.center), "normal follow must call easeTo");
    await page.waitFor(`(() => {
      const center = window.__trackHTMLMap.map.getCenter();
      return Math.abs(center.lng - (${state.snapshot.position.lon})) < 0.01 &&
        Math.abs(center.lat - (${state.snapshot.position.lat})) < 0.01;
    })()`, { description: "normal camera follow reaches marker", timeoutMs: 4000 });
    await page.waitFor("typeof window.__trackHTMLMap.map.isEasing !== 'function' || !window.__trackHTMLMap.map.isEasing()", {
      description: "normal camera follow easing settled",
    });

    // Re-enabling follow must recenter on the unchanged marker even after a manual pan while paused.
    assert.equal((await getState(page)).player.playing, false, "follow re-enable test must be paused");
    await page.evaluate(`(() => {
      const box = document.getElementById("playback-follow");
      box.checked = false;
      box.dispatchEvent(new Event("change", { bubbles: true }));
    })()`);
    assert.equal((await getState(page)).player.follow, false);
    await page.evaluate("(() => { window.__trackHTMLMap.map.jumpTo({ center: [0, 0] }); return true; })()");
    await page.waitFor(`(() => {
      const center = window.__trackHTMLMap.map.getCenter();
      return Math.abs(center.lng) < 0.01 && Math.abs(center.lat) < 0.01;
    })()`, { description: "manual map pan", timeoutMs: 2000 });
    await page.evaluate("window.__trackCameraCalls = []");
    await page.evaluate(`(() => {
      const box = document.getElementById("playback-follow");
      box.checked = true;
      box.dispatchEvent(new Event("change", { bubbles: true }));
    })()`);
    assert.equal((await getState(page)).player.follow, true);
    const reenabledCameraCalls = await page.evaluate("window.__trackCameraCalls.slice()");
    assert.ok(reenabledCameraCalls.some((call) => call.type === "ease" && call.center), "re-enabling follow must recenter on unchanged marker");
    await page.waitFor(`(() => {
      const center = window.__trackHTMLMap.map.getCenter();
      return Math.abs(center.lng - (${state.snapshot.position.lon})) < 0.01 &&
        Math.abs(center.lat - (${state.snapshot.position.lat})) < 0.01;
    })()`, { description: "re-enabled camera follow reaches unchanged marker", timeoutMs: 4000 });
    await page.waitFor("typeof window.__trackHTMLMap.map.isEasing !== 'function' || !window.__trackHTMLMap.map.isEasing()", {
      description: "re-enabled camera follow easing settled",
    });

    await page.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "reduce" }] });
    await page.waitFor("window.__aerolatchPlayback.isReducedMotion() === true", { description: "reduced motion media change" });
    await page.evaluate("window.__trackCameraCalls = []");
    await scrub(page, 25000);
    state = await getState(page);
    assert.equal(state.snapshot.state, "fix");
    assert.equal(state.snapshot.reduced_motion_step, true);
    assert.equal(state.snapshot.fix_index, 2);
    const reducedCameraCalls = await page.evaluate("window.__trackCameraCalls.slice()");
    assert.ok(reducedCameraCalls.some((call) => call.type === "jump" && call.center), "reduced motion follow must call jumpTo");
    assert.equal(reducedCameraCalls.some((call) => call.type === "ease"), false, "reduced motion follow must not animate with easeTo");
    const centerAfterJump = await page.evaluate("window.__trackHTMLMap.map.getCenter()");
    assert.ok(Math.abs(centerAfterJump.lng - state.snapshot.position.lon) < 0.001, `instant jump longitude ${JSON.stringify(centerAfterJump)}`);
    assert.ok(Math.abs(centerAfterJump.lat - state.snapshot.position.lat) < 0.001, `instant jump latitude ${JSON.stringify(centerAfterJump)}`);
    assert.equal(await page.evaluate("document.getElementById('playback-reduced-motion-note').hidden"), false);

    metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.routeSourceBuilds, 1, "static source must be built once");
    assert.equal(metrics.routeSourceSetDataCalls, 0, "static source must never be replaced per frame");
    assert.ok(metrics.currentTailMaxCoordinateCount <= 4, "current tail must remain lightweight");
    for (const url of page.externalUrls) {
      assert.equal(url, styleURL, `unexpected external URL after map interactions: ${url}`);
    }
    assert.equal(page.blockedExternalUrls.length, 0);
    assertNoPageErrors(page, "map synchronization scenario");
    t.diagnostic(`browser=${browserInfo.version}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

test("long recording remains responsive while route geometry stays static and trail updates stay incremental", { timeout: 120000 }, async (t) => {
  const fixture = longHTML();
  const browser = await ChromiumBrowser.launch({ webgl: true });
  let page;
  try {
    page = await openMap(browser, fixture.map, { externalHandler: mockedStyleHandler });
    assert.equal(page.externalUrls.size, 0, "no external requests before basemap opt-in on long recording");
    await clickID(page, "load-basemap");
    await page.waitFor("window.__trackHTMLMap.mapReady === true", {
      description: "long recording mocked map ready",
      timeoutMs: 30000,
    });
    assert.equal(page.blockedExternalUrls.length, 0);
    for (const url of page.externalUrls) {
      assert.equal(url, styleURL, `unexpected external URL on long recording: ${url}`);
    }
    let metrics = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(metrics.routeSourceBuilds, 1, "full route source must be built once");
    assert.equal(metrics.routeSourceSetDataCalls, 0, "full route source must not be setData per frame");
    assert.equal(metrics.routeEdgeFeatureCount, fixture.count - 1);
    assert.equal(metrics.routeFeatureCount, fixture.count + 1);

    // Within one recorded interval, frame-like scrubs update only the tail, not completed trail filters.
    await scrub(page, 1234500);
    const beforeWithin = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    await scrub(page, 1234600);
    const afterWithin = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    assert.equal(afterWithin.completedTrailUpdates, beforeWithin.completedTrailUpdates, "completed trail must not update between recorded fixes");
    assert.ok(afterWithin.currentTailSetDataCalls > beforeWithin.currentTailSetDataCalls, "lightweight tail must update between fixes");
    assert.equal(afterWithin.currentTailLastCoordinateCount, 2);
    assert.ok(afterWithin.currentTailMaxCoordinateCount <= 4);

    // Deterministic scrub burst across the long recording with a generous time bound.
    const scrubResult = await page.evaluate(`(() => {
      const input = document.getElementById("playback-timeline");
      const api = window.__aerolatchPlayback;
      const start = performance.now();
      for (let index = 0; index < 80; index++) {
        const time = (index * 31991) % ${fixture.durationMs};
        input.value = String(time);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
      const elapsed = performance.now() - start;
      return {
        elapsed,
        player: api.getPlayerState(),
        snapshot: api.getSnapshot(),
        route: api.getRouteState(),
        metrics: Object.assign({}, window.__trackHTMLMap.metrics),
      };
    })()`);
    assert.ok(scrubResult.elapsed < 5000, `80 scrubs took ${scrubResult.elapsed.toFixed(1)}ms (expected < 5000ms)`);
    assert.equal(scrubResult.metrics.routeSourceBuilds, 1);
    assert.equal(scrubResult.metrics.routeSourceSetDataCalls, 0);
    assert.ok(scrubResult.metrics.mapSyncCalls >= 80);
    assert.ok(scrubResult.metrics.completedTrailUpdates <= 90, `completed trail updated ${scrubResult.metrics.completedTrailUpdates} times for 80 scrubs`);
    assert.ok(scrubResult.metrics.currentTailMaxCoordinateCount <= 4);
    assert.equal(scrubResult.player.playing, false);

    // Actual playback advances responsively at 30x with static route geometry.
    await selectValue(page, "playback-speed", "30");
    await scrub(page, 0);
    const beforePlay = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    await clickID(page, "playback-play");
    await page.waitFor("window.__aerolatchPlayback.getPlayerState().playhead_ms >= 15000", {
      description: "long recording 30x playback advances",
      timeoutMs: 5000,
    });
    await clickID(page, "playback-pause");
    const afterPlay = await page.evaluate("Object.assign({}, window.__trackHTMLMap.metrics)");
    const playState = await getState(page);
    assert.equal(playState.player.playing, false);
    assert.ok(playState.player.playhead_ms >= 15000);
    assert.equal(afterPlay.routeSourceBuilds, 1);
    assert.equal(afterPlay.routeSourceSetDataCalls, 0);
    const syncDelta = afterPlay.mapSyncCalls - beforePlay.mapSyncCalls;
    const trailDelta = afterPlay.completedTrailUpdates - beforePlay.completedTrailUpdates;
    assert.ok(syncDelta > 0);
    assert.ok(trailDelta <= syncDelta, `completed trail updates ${trailDelta} should not exceed render syncs ${syncDelta}`);
    assert.ok(afterPlay.currentTailMaxCoordinateCount <= 4);
    assertNoPageErrors(page, "long recording scenario");
    t.diagnostic(`browser=${browserInfo.version}`);
    t.diagnostic(`fixture=${fixture.count} fixes; scrubElapsed=${scrubResult.elapsed.toFixed(1)}ms; playhead=${playState.player.playhead_ms}ms; syncs=${syncDelta}; trailUpdates=${trailDelta}`);
  } finally {
    if (page) await page.close();
    await browser.close();
  }
});

