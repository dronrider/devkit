import { createRequire } from "node:module";
import assert from "node:assert/strict";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, sid, token] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const context = await browser.newContext();
  context.setDefaultTimeout(6000);
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  const stream = page.waitForResponse((response) => response.url().includes("/sessions/" + sid + "?stream=1"));
  await page.goto(base + "/#demo/chat/" + sid);
  await page.locator(".chatfeed").getByText("Подготовь макет").waitFor();
  await stream;
  assert.equal((await context.request.post(base + "/__material")).status(), 204);

  const feed = page.locator(".chatfeed");
  const title = "Плавающий чат с иконкой возврата";
  const checkReply = async () => {
    const reply = feed.locator(".msg").filter({ hasText: "Слова до вложения." });
    await reply.getByText("Слова после вложения.", { exact: true }).waitFor();
    const screenshot = reply.getByRole("img", { name: "Обновлённый скриншот" });
    await screenshot.waitFor();
    await page.waitForFunction((name) => [...document.images].some((img) => img.alt === name && img.naturalWidth > 0),
      "Обновлённый скриншот");
    await screenshot.click();
    await page.getByRole("dialog", { name: "снимок Обновлённый скриншот" }).waitFor();
    await page.keyboard.press("Escape");
    await feed.getByText("Материал недоступен: Удалённый макет", { exact: true }).waitFor();
    assert.doesNotMatch(await feed.innerText(), /[\uE200\uE202\uE201]|"mode":|"path":/);
    return reply.getByRole("link", { name: title, exact: true });
  };
  const openPreview = async (link) => {
    const popup = page.waitForEvent("popup");
    await link.click();
    const preview = await popup;
    await preview.getByRole("button", { name: "Макет готов" }).click();
    await preview.getByRole("button", { name: "Макет работает" }).waitFor();
    assert.deepEqual(await preview.evaluate(() => {
      let storageBlocked = false;
      try {
        void window.localStorage;
      } catch (error) {
        storageBlocked = error.name === "SecurityError";
      }
      return [self.origin, storageBlocked, window.opener === null];
    }), ["null", true, true]);
    const blocked = preview.waitForEvent("console", (message) => message.text().includes("form-action 'none'"));
    await preview.evaluate(() => document.querySelector("form").submit());
    await blocked;
    await preview.close();
  };

  await openPreview(await checkReply());
  await page.reload();
  await openPreview(await checkReply());
  console.log("Живая реплика и история после F5: снимок, превью с изоляцией, статус отсутствующего материала, текст вокруг.");
} finally {
  await browser.close();
}
