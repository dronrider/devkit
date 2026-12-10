import { createRequire } from "node:module";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const { chromium } = createRequire(import.meta.url)("playwright");
const [executablePath] = process.argv.slice(2);
const base = "http://dashboard.test";
const app = await readFile("static/app.js", "utf8");
const browser = await chromium.launch({ executablePath, headless: true });
const active = { name: "active", enabled: true };
const missing = { name: "missing", enabled: true };
const paused = { name: "paused", enabled: false };
const snapshots = [
  { name: "active", age: "2м", buckets: [{ name: "week_all", used_pct: 31 }] },
  { name: "paused", age: "3ч 14м", buckets: [{ name: "week_all", used_pct: 47 }] },
  { name: "unlisted", age: "4ч", buckets: [] },
];

try {
  for (const [width, selector] of [[390, "#quota-card"], [1440, "#quota"]]) {
    const context = await browser.newContext({ viewport: { width, height: 900 } });
    const page = await context.newPage();
    let profiles = [active, missing, paused];
    let harnessStatus = 200;
    let auto = false;
    let delayHarness;
    let note = "Исходные снимки";
    await page.route(base + "/**", (route) => route.fulfill({ json: {} }));
    await page.route("**/api/projects", (route) => route.fulfill({
      json: { projects: [{ name: "demo" }] },
    }));
    await page.route(base + "/", (route) => route.fulfill({ path: "static/index.html" }));
    await page.route(base + "/assets/*", (route) =>
      route.fulfill({ path: "static/" + new URL(route.request().url()).pathname.split("/").pop() }));
    await page.route(base + "/assets/app.js", (route) => route.fulfill({
      body: app + "\nexport { harnesses, loadHarnesses };\n", contentType: "text/javascript",
    }));
    await page.route("**/api/harnesses", async (route) => {
      await delayHarness;
      await route.fulfill(harnessStatus === 503
        ? { status: 503, json: { error: "список недоступен" } }
        : { json: profiles
          ? { quota_profiles: profiles, harnesses: profiles.filter((p) => p.enabled)
            .map(({ name }) => ({ name, auto })) }
          : { quota_profiles: null, harnesses: [], note: "agentctl не ответил" } });
    });
    await page.route("**/api/quota", (route) => route.fulfill({
      json: { harnesses: snapshots, note, fail: { reason: "снимок не обновился", detail: "причина отказа" } },
    }));
    const box = page.locator(selector);
    const names = () => box.locator(".qsub").allTextContents();
    const initial = ["active", "missing", "unlisted"];
    let releaseHarness;
    if (width === 1440) {
      delayHarness = new Promise((resolve) => { releaseHarness = resolve; });
      await page.goto(base + "/#demo/new/task");
      await box.getByText("снимок 3ч 14м назад", { exact: true }).waitFor();
      assert.ok(await box.isVisible());
      assert.deepEqual(await names(), ["active", "paused", "unlisted"]);

      await page.evaluate(() => { location.hash = ""; });
      await box.getByText("снимки читаются...", { exact: true }).waitFor();
      assert.deepEqual(await names(), []);
      releaseHarness();
      delayHarness = undefined;
    } else {
      await page.goto(base + "/");
    }

    await box.getByText("снимка нет:", { exact: false }).waitFor();
    assert.ok(await box.isVisible(), `${width}: блок подписок скрыт`);
    assert.deepEqual(await names(), initial, `${width}: состав подписок при отключении`);
    assert.ok(await box.getByText("31%", { exact: true }).isVisible());

    const why = box.getByRole("button", { name: "почему" });
    const harnessModule = await page.evaluateHandle(() => import("/assets/app.js"));
    auto = true;
    delayHarness = new Promise((resolve) => { releaseHarness = resolve; });
    const requested = page.waitForRequest((r) => r.url().endsWith("/api/harnesses"));
    await page.evaluate(({ loadHarnesses }) => {
      void loadHarnesses();
    }, harnessModule);
    await requested;
    await why.focus();
    const focused = await why.elementHandle();
    releaseHarness();
    delayHarness = undefined;
    await page.waitForFunction(({ harnesses }) => harnesses().some((h) => h.auto), harnessModule);
    assert.ok(await focused.evaluate((node) => node === document.activeElement),
      `${width}: ответ с теми же профилями сбросил фокус`);

    async function refresh(mark) {
      note = mark;
      const status = page.waitForResponse((r) => r.url().endsWith("/api/harnesses"));
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
      assert.equal((await status).status(), harnessStatus);
      await box.getByText(mark, { exact: true }).waitFor();
    }

    harnessStatus = 503;
    await refresh("Ошибка HTTP");
    await page.waitForFunction(({ harnesses }) => harnesses().length === 0, harnessModule);
    assert.deepEqual(await names(), initial, `${width}: состав подписок при ошибке HTTP`);

    harnessStatus = 200;
    profiles = null;
    await refresh("Ошибка чтения профилей");
    assert.deepEqual(await names(), initial, `${width}: состав подписок при отказе agentctl`);

    profiles = [active, missing, { ...paused, enabled: true }];
    await why.focus();
    await refresh("Профиль включён");
    await box.getByText("снимок 3ч 14м назад", { exact: true }).waitFor();
    assert.deepEqual(await names(), ["active", "missing", "paused", "unlisted"]);
    assert.ok(await box.getByText("47%", { exact: true }).isVisible());
    assert.ok(await why.evaluate((node) => node === document.activeElement),
      `${width}: смена состава подписок сбросила фокус`);

    profiles = [active, missing, paused];
    await refresh("Профиль снова отключён");
    await box.getByText("снимок 3ч 14м назад", { exact: true }).waitFor({ state: "detached" });
    assert.deepEqual(await names(), initial, `${width}: отключение без перезагрузки`);

    await page.evaluate(() => { location.hash = "demo/new/task"; });
    const create = page.getByRole("button", { name: "Завести задачу", exact: true });
    await create.waitFor();
    if (width === 1440) {
      assert.ok(await box.isVisible());
      assert.deepEqual(await names(), ["active", "missing", "paused", "unlisted"]);
      assert.ok(await box.getByText("снимок 3ч 14м назад", { exact: true }).isVisible());
      await why.press("Enter");
      await box.getByText("причина отказа", { exact: true }).waitFor();
      await box.getByRole("button", { name: "скрыть" }).press("Enter");
    } else {
      await box.waitFor({ state: "detached" });
    }

    await page.evaluate(() => { location.hash = ""; });
    await create.waitFor({ state: "detached" });
    await box.getByText("снимка нет:", { exact: false }).waitFor();
    assert.deepEqual(await names(), initial, `${width}: состав при возврате на главную`);
    if (width === 1440) {
      assert.ok(await why.evaluate((node) => node === document.activeElement),
        "возврат на главную сбросил фокус в колонке подписок");
    }
    await context.close();
    console.log(`${width}: отключение, сбой списка, повторное включение, переходы и фокус прошли`);
  }
} finally {
  await browser.close();
}
