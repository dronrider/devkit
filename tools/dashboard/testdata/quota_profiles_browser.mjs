import { createRequire } from "node:module";
import assert from "node:assert/strict";

const { chromium } = createRequire(import.meta.url)("playwright");
const [executablePath] = process.argv.slice(2);
const base = "http://dashboard.test";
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
    let note = "Исходные снимки";
    await page.route(base + "/**", (route) => route.fulfill({ json: {} }));
    await page.route(base + "/", (route) => route.fulfill({ path: "static/index.html" }));
    await page.route(base + "/assets/*", (route) =>
      route.fulfill({ path: "static/" + new URL(route.request().url()).pathname.split("/").pop() }));
    await page.route("**/api/harnesses", (route) => route.fulfill(harnessStatus === 503
      ? { status: 503, json: { error: "список недоступен" } }
      : { json: profiles
        ? { quota_profiles: profiles, harnesses: profiles.filter((p) => p.enabled)
          .map(({ name }) => ({ name, auto: false })) }
        : { quota_profiles: null, harnesses: [], note: "agentctl не ответил" } }));
    await page.route("**/api/quota", (route) => route.fulfill({ json: { harnesses: snapshots, note } }));
    await page.goto(base + "/");

    const box = page.locator(selector);
    const names = () => box.locator(".qsub").allTextContents();
    const initial = ["active", "missing", "unlisted"];
    await box.getByText("снимка нет:", { exact: false }).waitFor();
    assert.ok(await box.isVisible(), `${width}: блок подписок скрыт`);
    assert.deepEqual(await names(), initial, `${width}: состав подписок при отключении`);
    assert.ok(await box.getByText("31%", { exact: true }).isVisible());

    async function refresh(mark) {
      note = mark;
      const status = page.waitForResponse((r) => r.url().endsWith("/api/harnesses"));
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
      assert.equal((await status).status(), harnessStatus);
      await box.getByText(mark, { exact: true }).waitFor();
    }

    harnessStatus = 503;
    await refresh("Ошибка HTTP");
    assert.deepEqual(await names(), initial, `${width}: состав подписок при ошибке HTTP`);

    harnessStatus = 200;
    profiles = null;
    await refresh("Ошибка чтения профилей");
    assert.deepEqual(await names(), initial, `${width}: состав подписок при отказе agentctl`);

    profiles = [active, missing, { ...paused, enabled: true }];
    await refresh("Профиль включён");
    await box.getByText("снимок 3ч 14м назад", { exact: true }).waitFor();
    assert.deepEqual(await names(), ["active", "missing", "paused", "unlisted"]);
    assert.ok(await box.getByText("47%", { exact: true }).isVisible());
    await context.close();
    console.log(`${width}: отключение, сбой списка и повторное включение прошли`);
  }
} finally {
  await browser.close();
}
