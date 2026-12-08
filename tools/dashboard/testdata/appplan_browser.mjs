import { createRequire } from "node:module";
import assert from "node:assert/strict";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, token, sid, other] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
const context = await browser.newContext();
const errors = [];
const active = "#cpin .cslot:not(.off) .ringwrap";
const first = "Снять показания";
const second = "Сверить сумму";
const page = await context.newPage();
page.on("pageerror", error => errors.push(String(error)));

async function pulse(id, plan) {
  const request = await page.waitForRequest(request => {
    const url = new URL(request.url());
    return url.pathname === "/api/projects/demo/pulse" && url.searchParams.get("sid") === id;
  }, { timeout: 9000 });
  const response = await request.response();
  assert(response?.ok(), "неудачный запрос /pulse");
  const data = await response.json();
  assert.deepEqual((data.plan || []).map(({ text, state }) => [text, state]), plan);
}

async function ring(plan, fraction, sameNode = false) {
  await page.waitForFunction(({ active, plan, fraction, sameNode }) => {
    const node = document.querySelector(active);
    if (!node?.classList.contains("open") || (sameNode && node !== window.checkedRing)) return false;
    const rows = Array.from(node.querySelectorAll(".plist .prow2"), row => [
      row.querySelector(".ptext2")?.textContent,
      Array.from(row.classList).find(name => name.startsWith("p-"))?.slice(2),
    ]);
    const count = Array.from(node.querySelectorAll(".rfrac .rnum"), number => number.textContent).join("/");
    const empty = Array.from(node.querySelectorAll(".pempty")).some(row => row.textContent === "Плана пока нет");
    return empty === (plan.length === 0) && count === fraction && JSON.stringify(rows) === JSON.stringify(plan);
  }, { active, plan, fraction, sameNode }, { timeout: 6000 });
}

try {
  const login = await context.request.post(base + "/api/login", { data: { token } });
  assert.equal(login.status(), 200);
  await page.addInitScript(() => localStorage.setItem("devkit.poll.pulse", "150"));
  const started = pulse(sid, []);
  await page.goto(base + "/#demo/chat/" + sid);
  await started;
  await page.locator(active).click();
  await ring([], "");
  await page.evaluate(active => { window.checkedRing = document.querySelector(active); }, active);
  console.log("Плана пока нет");
  const stages = [
    { plan: [[first, "pending"], [second, "pending"]], count: "0/2" },
    { plan: [[first, "in_progress"], [second, "pending"]], count: "0/2" },
    { plan: [[first, "completed"], [second, "in_progress"]], count: "1/2" },
    { plan: [[first, "completed"], [second, "completed"]], count: "2/2" },
  ];
  for (const [index, { plan, count }] of stages.entries()) {
    const advance = await context.request.post(base + "/__app_plan_advance/" + (index + 1), { timeout: 90000 });
    assert.equal(advance.status(), 204, await advance.text());
    try {
      await pulse(sid, plan);
      await ring(plan, count, true);
    } catch (error) {
      throw new Error(`нет перехода ${JSON.stringify(plan)} в /pulse или кружке`, { cause: error });
    }
    const current = plan.find(([, state]) => state === "in_progress");
    console.log([count, current?.[0], plan.map(([, state]) => state).join(", ")].filter(Boolean).join(" | "));
  }
  if (other) {
    const neighborPlan = [["План соседнего чата", "pending"]];
    const switched = pulse(other, neighborPlan);
    await page.evaluate(other => { location.hash = "#demo/chat/" + other; }, other);
    await switched;
    await page.locator(active).click();
    await ring(neighborPlan, "0/1");
    console.log("Соседний чат 0/1");
  }
  assert.equal(await page.evaluate(() => Boolean(window.checkedRing)), true, "страница перезагрузилась");
  assert.deepEqual(errors, []);
  console.log("Страница без перезагрузки");
} finally {
  await browser.close();
}
