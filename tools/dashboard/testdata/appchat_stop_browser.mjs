import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, sid, token] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const context = await browser.newContext();
  context.setDefaultTimeout(6000);
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  const url = base + "/api/projects/demo/chats/" + sid;
  const idle = page.waitForResponse(url + "/status");
  await page.goto(base + "/#demo/chat/" + sid);
  await page.locator(".chatfeed").getByText("начало разговора", { exact: true }).waitFor();
  const initial = await (await idle).json();
  assert.equal(initial.live, true);
  assert.equal(initial.busy, false);
  const stop = page.locator(".chatwrap .cstop");
  assert.equal(await stop.isVisible(), false, "свободный чат не показывает «Стоп»");

  const say = page.waitForResponse(url + "/say");
  await page.locator(".chatwrap textarea").fill("запусти следующий ход");
  await page.locator(".chatwrap .csend").click();
  assert.ok((await say).ok());
  await stop.waitFor({ state: "visible" }).catch((err) => {
    throw new Error("в уже открытом чате кнопка «Стоп» не появилась после начала хода", { cause: err });
  });

  assert.match(await stop.getAttribute("aria-label"), /Стоп/);
  const response = page.waitForResponse(url + "/stop");
  await stop.click();
  const stopped = await response;
  assert.equal(stopped.request().method(), "POST");
  assert.deepEqual(stopped.request().postDataJSON(), {});
  assert.ok(stopped.ok(), await stopped.text());
  assert.equal((await stopped.json()).way, "stopped");
  await stop.waitFor({ state: "hidden" });
} finally {
  await browser.close();
}
