import { createRequire } from "node:module";
import assert from "node:assert/strict";
import os from "node:os";

const [base, executablePath, modules] = process.argv.slice(2);
const scenario = process.env.DK1879_SCENARIO || "list";
const temperature = process.env.DK1879_TEMP || "cold";
const load = process.env.DK1879_LOAD || "idle";
const repetitions = Number(process.env.DK1879_COUNT || "30");
if (!["list", "task", "chat"].includes(scenario) || !["cold", "warm"].includes(temperature) || !["idle", "writer", "slow"].includes(load) ||
    !Number.isInteger(repetitions) || repetitions < 1 || repetitions > 100) throw Error("invalid measurement settings");
const { chromium } = createRequire(modules + "/playwright/package.json")("playwright");
const browser = await chromium.launch({ executablePath, headless: true });
const loadStart = os.loadavg()[0];
const samples = [];
let errors = 0, incomplete = 0, setupErrors = 0;

async function contextPage() {
  const context = await browser.newContext();
  const login = await context.request.post(base + "/api/login", { data: { token: ["test", "token"].join("-") } });
  assert.equal(login.status(), 200);
  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const pending = new Set();
  page.on("request", (request) => { if (request.url().includes("/api/") && request.resourceType() !== "eventsource") pending.add(request); });
  page.on("requestfinished", (request) => pending.delete(request));
  page.on("requestfailed", (request) => pending.delete(request));
  page.__perfPending = pending;
  await page.addInitScript(() => {
    window.__longTasks = [];
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) window.__longTasks.push({ start: e.startTime, duration: e.duration });
    }).observe({ type: "longtask", buffered: true });
  });
  await page.goto(base + "/#project1");
  await page.locator("#projects .sitem").first().waitFor();
  assert.equal(await page.locator("#projects .sitem").count(), 7);
  return { context, page };
}

async function prepare(page) {
  if (scenario === "chat" && await page.locator("#cpanel").isVisible()) {
    await page.locator("#cpin .cslot:not(.off) .nx").click();
    await page.locator("#cpanel").waitFor({ state: "hidden" });
  }
  const project = scenario === "list" ? "project2" : "project1";
  await page.locator("#projects .sitem").filter({ hasText: project }).click();
  await page.locator('#groups tr.trow[data-pkey="XR-0001"]').filter({ hasText: "Проект " + (scenario === "list" ? "2" : "1") + " проверка 1" }).waitFor();
  if (scenario === "chat") {
    await page.locator("#chats").click();
    const slot = page.locator("#cpin .cslot:not(.off)");
    await slot.locator(".cdpick").click();
    await slot.locator(".cdrow").filter({ hasText: "Другой чат стенда" }).click();
    await page.locator("#cpin .cslot:not(.off) .chatfeed .msg").getByText("Другой чат стенда", { exact: true }).waitFor();
    await page.waitForFunction(() => location.hash.endsWith("/chat/perf-other"));
    const other = page.locator("#cpin .cslot:not(.off)");
    await other.locator(".cdpick").click();
    await other.locator(".cdrow").filter({ hasText: "Проверка стенда" }).waitFor();
  }
}

async function act(page) {
  if (scenario === "list") {
    await page.locator("#projects .sitem").filter({ hasText: "project1" }).click();
    await page.locator('#groups tr.trow[data-pkey="XR-0001"]').filter({ hasText: "Проект 1 проверка 1" }).waitFor();
  } else if (scenario === "task") {
    await page.locator("#groups tr.trow").filter({ hasText: "XR-0001" }).click();
    await Promise.race([
      page.getByText("Материал стенда.", { exact: true }).waitFor(),
      page.locator("#groups .tpage .error").waitFor().then(() => { throw Error("task response failed"); }),
    ]);
  } else {
    await page.locator("#cpin .cslot:not(.off) .cdrow").filter({ hasText: "Проверка стенда" }).click();
    await page.locator("#cpin .cslot:not(.off) .chatfeed .msg").getByText("Сообщение готовности стенда", { exact: true }).last().waitFor();
  }
}

async function sample(page, warmup = false) {
  await prepare(page);
  if (temperature === "cold") await page.request.post(base + "/__perf_reset__");
  if (load === "slow") assert.equal((await page.request.post(base + "/__perf_neighbor__")).status(), 204);
  if (process.env.DK1879_DELAY_STAGE === "queue") assert.equal((await page.request.post(base + "/__perf_queue__")).status(), 204);
  if (load === "writer" && !warmup) assert.equal((await page.request.post(base + "/__perf_writer_start__")).status(), 204);
  let measured, onRequest, onResponse, onFailure;
  try {
  await page.evaluate((delayBrowser) => {
    window.__perfStart = null;
    window.__perfInjected = 0;
    document.addEventListener("click", () => {
      window.__perfStart = performance.now();
      if (delayBrowser) { const start = performance.now(), until = start + 250; while (performance.now() < until) {} window.__perfInjected = performance.now() - start; }
    }, { once: true, capture: true });
    performance.clearResourceTimings();
  }, process.env.DK1879_DELAY_STAGE === "browser");
  let requestErrors = 0, cancelledRequests = 0, actionError = null;
  const targetPath = scenario === "list" ? "/api/projects/project1/board"
    : scenario === "task" ? "/api/projects/project1/tasks/XR-0001"
    : "/api/projects/project1/sessions/perf-chat";
  const targetStarts = [];
  onRequest = (request) => {
    if (request.method() === "GET" && request.resourceType() !== "eventsource" && new URL(request.url()).pathname === targetPath) targetStarts.push({ request, observed: Date.now() });
  };
  page.on("request", onRequest);
  onResponse = (response) => { if (response.url().includes("/api/") && response.status() >= 400) { requestErrors++; if (process.env.DK1879_DEBUG) process.stderr.write(`status ${response.status()} ${new URL(response.url()).pathname}\n`); } };
  onFailure = (request) => { if (request.url().includes("/api/")) { if (request.failure()?.errorText === "net::ERR_ABORTED") cancelledRequests++; else requestErrors++; if (process.env.DK1879_DEBUG) process.stderr.write(`failure ${request.failure()?.errorText} ${new URL(request.url()).pathname}\n`); } };
  page.on("response", onResponse);
  page.on("requestfailed", onFailure);
  let verifyRoute;
  let releaseFeed;
  let feedRequested;
  if (process.env.DK1879_VERIFY_FEED && scenario === "chat") {
    const gate = new Promise((resolve) => { releaseFeed = resolve; });
    feedRequested = new Promise((resolve) => {
      verifyRoute = async (route) => { resolve(); await gate; await route.continue(); };
    });
    await page.route("**/api/projects/project1/sessions/perf-chat?n=*", verifyRoute);
  }
  const failRoute = (route) => route.fulfill({ status: 503, contentType: "application/json", body: "{}" });
  if (process.env.DK1879_TEST_FAIL && scenario === "task") await page.route("**/api/projects/project1/tasks/XR-0001", failRoute);
  try {
    const action = act(page);
    if (feedRequested) {
      try {
        await Promise.race([feedRequested, new Promise((_, reject) => setTimeout(() => reject(Error("feed request missing")), 10000))]);
        assert.equal(await page.locator("#cpin .cslot:not(.off) .chatfeed .msg").getByText("Сообщение готовности стенда", { exact: true }).count(), 0);
      } finally { releaseFeed(); }
    }
    await action;
  } catch (err) {
    if (process.env.DK1879_VERIFY_FEED) throw err;
    actionError = err;
    if (process.env.DK1879_DEBUG) process.stderr.write(String(err && err.stack || err) + "\n");
  } finally {
    if (verifyRoute) await page.unroute("**/api/projects/project1/sessions/perf-chat?n=*", verifyRoute);
    if (process.env.DK1879_TEST_FAIL && scenario === "task") await page.unroute("**/api/projects/project1/tasks/XR-0001", failRoute);
  }
  measured = await page.evaluate(async () => {
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const end = performance.now(), start = window.__perfStart;
    if (start === null) return null;
    const resources = performance.getEntriesByType("resource").filter((e) => e.name.includes("/api/") && e.responseEnd >= start && e.startTime <= end);
    return {
      start_ms: performance.timeOrigin + start, end_ms: performance.timeOrigin + end,
      elapsed_ms: end - start,
      browser_injected_ms: window.__perfInjected,
      request_count: resources.length,
      request_ms: resources.reduce((n, e) => n + e.duration, 0),
      transfer_ms: resources.reduce((n, e) => n + Math.max(0, e.responseEnd - e.responseStart), 0),
      target_transfer_ms: resources.filter((e) => new URL(e.name).pathname === "/api/projects/project1/tasks/XR-0001").reduce((n, e) => n + Math.max(0, e.responseEnd - e.responseStart), 0),
      longtask_ms: window.__longTasks.filter((e) => e.start + e.duration >= start && e.start <= end).reduce((n, e) => n + e.duration, 0),
    };
  });
  if (!measured) return { failed: true, metrics: null };
  measured.cancelled_requests = cancelledRequests;
  const drainUntil = Date.now() + 2000;
  while (page.__perfPending.size && Date.now() < drainUntil) await new Promise((resolve) => setTimeout(resolve, 25));
  measured.pending_requests = page.__perfPending.size;
  const drainEnd = Date.now();
  const starts = targetStarts.map(({request, observed}) => {
    const captured = request.timing().startTime;
    return captured > 1e12 ? captured : observed;
  });
  measured.target_requests_before_ready = starts.filter((start) => start >= measured.start_ms - 2 && start <= measured.end_ms + 2).length;
  measured.target_requests = starts.filter((start) => start >= measured.start_ms - 2 && start <= drainEnd + 2).length;
  measured.target_pending = targetStarts.filter(({request}) => page.__perfPending.has(request)).length;
  measured.api_errors = requestErrors;
  const failed = Boolean(actionError || requestErrors);
  const uncertain = !failed && measured.target_pending > 0;
  if (!failed && !uncertain) measured.useful_ms = measured.elapsed_ms;
  const events = await (await page.request.get(base + "/__perf_events__")).json() || [];
  const overlap = events.filter((e) => e.end_ms >= measured.start_ms && e.start_ms <= measured.end_ms);
  if (overlap.length) {
    measured.queue_ms = overlap.reduce((n, e) => n + e.queue_ms, 0);
    measured.cli_ms = overlap.reduce((n, e) => n + e.execution_ms, 0);
  }
  const serverEvents = await (await page.request.get(base + "/__perf_server__")).json() || [];
  const serverOverlap = serverEvents.filter((e) => e.end_ms >= measured.start_ms && e.start_ms <= measured.end_ms);
  if (serverOverlap.length) measured.server_ms = serverOverlap.reduce((n, e) => n + e.execution_ms, 0);
  const targetServer = serverOverlap.filter((e) => e.target);
  if (targetServer.length) {
    measured.target_server_ms = targetServer.reduce((n, e) => n + e.execution_ms, 0);
    const injected = targetServer.reduce((n, e) => n + e.injected_ms, 0);
    if (injected && process.env.DK1879_DELAY_STAGE === "server") measured.server_injected_ms = injected;
    if (injected && process.env.DK1879_DELAY_STAGE === "transfer") measured.transfer_injected_ms = injected;
  }
  const snapshots = await (await page.request.get(base + "/__perf_resources__?start=" + measured.start_ms + "&end=" + measured.end_ms)).json() || [];
  const baseline = snapshots.filter((s) => s.time_ms < measured.start_ms).at(-1);
  const inside = snapshots.filter((s) => s.time_ms >= measured.start_ms && s.time_ms <= measured.end_ms);
  if (inside.length) {
    const before = new Map((baseline?.processes || []).map(([pid, , read]) => [pid, read]));
    const seen = new Map();
    let peak = 0, unreadable = 0;
    for (const snap of inside) {
      let rss = 0;
      for (const [pid, memory, read] of snap.processes) {
        rss += memory;
        if (read === null) unreadable++;
        else seen.set(pid, Math.max(seen.get(pid) || 0, read));
      }
      peak = Math.max(peak, rss);
    }
    measured.observed_processes = new Set(inside.flatMap((s) => s.processes.map((p) => p[0]))).size;
    measured.sampled_peak_bytes = peak;
    measured.sampled_disk_read_bytes = [...seen].reduce((sum, [pid, read]) => sum + Math.max(0, read - (before.get(pid) || 0)), 0);
    measured.resource_samples = inside.length;
    measured.resource_unreadable = unreadable;
  }
  const stages = await (await page.request.get(base + "/__perf_stages__")).json() || [];
  for (const name of ["board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after"]) {
    const matches = stages.filter((e) => e.name === name && e.end_ms >= measured.start_ms && e.start_ms <= measured.end_ms);
    if (matches.length) {
      measured["cli_" + name + "_ms"] = matches.reduce((n, e) => n + e.duration_ms, 0);
      const injected = matches.reduce((n, e) => n + e.injected_ms, 0);
      if (injected) measured["cli_" + name + "_injected_ms"] = injected;
    }
  }
  const targetPids = new Set(stages.filter((e) => e.end_ms >= measured.start_ms && e.start_ms <= measured.end_ms).map((e) => e.pid));
  if (targetPids.size) {
    measured.cli_processes = targetPids.size;
    measured.cli_known_read_bytes = [...targetPids].reduce((sum, pid) => sum + Math.max(...stages.filter((e) => e.pid === pid).map((e) => e.known_read_bytes)), 0);
  }
  const processes = await (await page.request.get(base + "/__perf_processes__")).json() || [];
  const observed = processes.filter((e) => e.end_ns / 1e6 >= measured.start_ms && e.start_ns / 1e6 <= measured.end_ms);
  if (observed.length) {
    measured.taskctl_peak_bytes = Math.max(...observed.map((e) => e.max_rss_bytes));
    measured.taskctl_input_blocks = observed.reduce((sum, e) => sum + e.input_blocks, 0);
  }
  const git = await (await page.request.get(base + "/__perf_git__")).json() || [];
  const gitOverlap = git.filter((e) => e.end_ns / 1e6 >= measured.start_ms && e.start_ns / 1e6 <= measured.end_ms);
  if (gitOverlap.length) {
    measured.git_ms = gitOverlap.reduce((sum, e) => sum + (e.end_ns - e.start_ns) / 1e6, 0);
    measured.git_processes = gitOverlap.length;
    const injected = gitOverlap.reduce((sum, e) => sum + e.injected_ns / 1e6, 0);
    if (injected) measured.git_injected_ms = injected;
  }
  delete measured.start_ms;
  delete measured.end_ms;
  return { failed, incomplete: uncertain, metrics: measured };
  } finally {
    if (onRequest) page.off("request", onRequest);
    if (onResponse) page.off("response", onResponse);
    if (onFailure) page.off("requestfailed", onFailure);
    if (load === "writer" && !warmup) {
      const response = await page.request.post(base + "/__perf_writer_stop__");
      assert.equal(response.status(), 200);
      const result = await response.json();
      if (measured) measured.writer_writes = result.writes;
    }
  }
}

function stats(values) {
  const sorted = values.sort((a, b) => a - b);
  return { count: sorted.length, p50: sorted[Math.ceil(sorted.length * .5) - 1],
    p95: sorted[Math.ceil(sorted.length * .95) - 1], max: sorted.at(-1) };
}

try {
  let pair;
  if (temperature === "warm") {
    pair = await contextPage();
    for (;;) {
      try { const warmup = await sample(pair.page, true); if (warmup.failed || warmup.incomplete) throw Error("warm setup failed"); break; }
      catch (err) {
        setupErrors++;
        if (process.env.DK1879_DEBUG) process.stderr.write(String(err && err.stack || err) + "\n");
        await pair.context.close();
        if (setupErrors >= 3) throw Error("warm setup failed");
        pair = await contextPage();
      }
    }
  }
  for (let i = 0; i < repetitions; i++) {
    try {
      if (temperature === "cold") pair = await contextPage();
      const result = await sample(pair.page);
      if (result.metrics) samples.push(result.metrics);
      if (result.failed) errors++;
      if (result.incomplete) incomplete++;
    } catch (err) {
      if (process.env.DK1879_DEBUG) process.stderr.write(String(err && err.stack || err) + "\n");
      errors++;
      if (temperature === "warm") {
        await pair.context.close();
        pair = await contextPage();
        const warmup = await sample(pair.page, true);
        if (warmup.failed || warmup.incomplete) setupErrors++;
      }
    } finally {
      if (temperature === "cold" && pair) await pair.context.close();
    }
  }
  if (temperature === "warm") await pair.context.close();
  const metrics = {};
  const injectedKeys = ["board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after"].map((name) => "cli_" + name + "_injected_ms");
  for (const key of [...injectedKeys, "git_injected_ms", "server_injected_ms", "transfer_injected_ms", "browser_injected_ms", "useful_ms", "elapsed_ms", "api_errors", "target_requests", "target_requests_before_ready", "target_pending", "writer_writes", "request_count", "request_ms", "server_ms", "target_server_ms", "transfer_ms", "target_transfer_ms", "longtask_ms", "queue_ms", "cli_ms", "cancelled_requests", "pending_requests", "cli_board_ms", "cli_archive_ms", "cli_edges_ms", "cli_board_times_ms", "cli_stage_view_ms", "cli_render_ms", "observed_processes", "sampled_peak_bytes", "sampled_disk_read_bytes", "resource_samples", "resource_unreadable", "cli_processes", "cli_known_read_bytes", "taskctl_peak_bytes", "taskctl_input_blocks", "git_ms", "git_processes", "cli_lock_wait_ms", "cli_lock_held_ms", "cli_docs_before_ms", "cli_docs_after_ms"]) {
    const values = samples.map((s) => s[key]).filter((value) => value !== undefined);
    if (values.length) metrics[key] = stats(values);
  }
  process.stdout.write(JSON.stringify({ version: process.env.DK1879_VERSION, stand_hash: process.env.DK1879_STAND_HASH, scenario, temperature, load, count: repetitions,
    errors, incomplete, setup_errors: setupErrors, prefill_messages: Number(process.env.DK1879_PREFILL_CHAT || "0"), machine_load_1m_start: loadStart, machine_load_1m_end: os.loadavg()[0], metrics, complete: false }));
} finally {
  await browser.close();
}
