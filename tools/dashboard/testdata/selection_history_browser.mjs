import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, token] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
const context = await browser.newContext();
await context.addInitScript(() => {
  localStorage.setItem("devkit.poll.ask", "250");
});

try {
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  const sid = "aa144600-1111-4111-8111-111111111111";
  const transcriptURL = "**/sessions/" + sid + "?*";
  const errors = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  await page.goto(base + "/#demo/chat/" + sid);
  const feed = page.locator(".chatfeed");
  const marks = feed.locator(".caskpick");
  const fallback = feed.locator(".askfb");
  const live = feed.locator('input.caskpick:not(:disabled)');
  const original = feed.locator(".msg:not(.askfb)").filter({ has: page.locator(".caskpick") });
  await original.waitFor();
  const originalKey = await original.getAttribute("data-message-key");
  assert.ok(originalKey, "у исходного вопроса должен быть ключ реплики");
  const sent = page.waitForResponse((response) => response.url().endsWith("/say") && response.request().method() === "POST");
  await page.getByRole("button", { name: "По рекомендации", exact: true }).click();
  assert.equal((await sent).status(), 200);
  await feed.locator(".caskpick:disabled").first().waitFor();
  const closed = await context.request.get(base + "/api/projects/demo/chats/" + sid + "/ask");
  assert.equal(closed.status(), 200);
  assert.ok(!(await closed.json()).ask, "после ответа признак ожидания снят");

  // Отдаём последние реплики без вопросов агента до восстановления ленты.
  await page.route(transcriptURL, async (route) => {
    if (new URL(route.request().url()).searchParams.has("stream")) return route.continue();
    const response = await route.fetch();
    const body = await response.json();
    body.items = (body.items || []).filter((item) => item.role !== "assistant");
    await route.fulfill({ response, json: body });
  });
  await page.reload();
  await feed.locator(".mlist").getByText("работа идёт", { exact: true }).waitFor();
  assert.equal(await fallback.count(), 0, "отвеченный вопрос не дописывается к неполной ленте");
  assert.equal(await marks.count(), 0, "в неполной ленте без ожидания нет отметок вопроса");

  assert.equal((await context.request.get(base + "/__scenario?do=fresh")).status(), 200);
  await fallback.locator("input.caskpick:not(:disabled)").first().waitFor();
  assert.equal(await fallback.count(), 1, "в неполной ленте есть только допись открытого вопроса");
  assert.equal(await marks.count(), 3, "отметки принадлежат открытому вопросу");
  assert.equal(await live.count(), 3, "варианты открытого вопроса доступны");
  await live.nth(1).check();

  await page.unroute(transcriptURL);
  await page.reload();
  const historical = feed.locator('[data-message-key="' + originalKey + '"] .caskpick:disabled');
  await historical.first().waitFor();
  await live.first().waitFor();
  assert.equal(await historical.count(), 3, "отметки вернулись вместе с исходной репликой");
  assert.equal(await historical.and(page.locator(":checked")).count(), 2, "выбранные варианты сохранились");
  assert.equal(await fallback.count(), 0, "варианты открытого вопроса вернулись к его реплике");
  assert.equal(await live.count(), 3);
  assert.ok(await live.nth(1).isChecked(), "выбор открытого вопроса сохранился");
  assert.deepEqual(errors, []);
  console.log(JSON.stringify({ partialHistory: true, restoredHistory: true, nextQuestion: true, errors }));
} finally {
  await context.close();
  await browser.close();
}
