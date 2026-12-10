import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, token, widthArg] = process.argv.slice(2);
const width = Number(widthArg);
const quotaFailure = "харнес codex: источник квоты недоступен";
const ordinaryFailure = "харнес other: соседний источник недоступен";
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const context = await browser.newContext({ viewport: { width, height: 860 } });
  context.setDefaultTimeout(5000);
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  await page.clock.install();
  await page.goto(base);
  const block = page.locator(width === 390 ? "#quota-card" : "#quota");
  await block.getByText("12%", { exact: true }).waitFor();
  await block.locator(".qage").filter({ hasText: "снимок от 13:30" }).waitFor();
  const documentURL = page.url();
  let projectsReads = 0;
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/projects") projectsReads++;
  });

  async function fixture(stage) {
    assert.equal((await context.request.post(base + "/test-quota/" + stage)).status(), 204);
  }

  async function poll() {
    const response = page.waitForResponse(base + "/api/quota");
    await page.clock.fastForward(60000);
    const read = await response;
    assert.ok(read.ok());
    return read.json();
  }

  await fixture("fail");
  assert.equal((await poll()).fail?.detail, `${quotaFailure}\n${ordinaryFailure}`);
  await block.getByText("снимок не обновился", { exact: true }).waitFor();
  await block.getByText("12%", { exact: true }).waitFor();
  await block.locator(".qage").filter({ hasText: "снимок от 13:30, 10м назад" }).waitFor();

  await block.getByRole("button", { name: "почему" }).press("Enter");
  const details = block.locator(".qwhy");
  await details.filter({ hasText: quotaFailure }).waitFor();
  await details.filter({ hasText: ordinaryFailure }).waitFor();
  assert.ok((await details.innerText()).includes(`${quotaFailure}\n${ordinaryFailure}`));
  await fixture("fail");
  assert.ok((await poll()).fail);
  await block.locator(".qage").filter({ hasText: "снимок от 13:30, 20м назад" }).waitFor();
  await details.filter({ hasText: "последняя попытка 0м назад" }).waitFor();
  assert.equal(await page.locator(":focus").textContent(), "скрыть");

  await fixture("recover");
  assert.equal((await poll()).fail?.detail, ordinaryFailure);
  await block.getByText("24%", { exact: true }).waitFor();
  await block.locator(".qage").filter({ hasText: "снимок от 14:00" }).waitFor();
  await details.filter({ hasText: ordinaryFailure }).waitFor();
  assert.doesNotMatch(await details.innerText(), /источник квоты недоступен/);
  assert.equal(await page.locator(":focus").textContent(), "скрыть");

  await fixture("recover-ordinary");
  assert.equal((await poll()).fail, undefined, "API оставил прежний отказ");
  await block.locator(".qfail").waitFor({ state: "detached" });
  assert.equal(projectsReads, 0, "опрос квоты перечитал главную");
  assert.equal(page.url(), documentURL);
} finally {
  await browser.close();
}
