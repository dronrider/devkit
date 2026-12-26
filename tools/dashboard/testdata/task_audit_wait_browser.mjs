import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, token, reportPath] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const context = await browser.newContext();
  context.setDefaultTimeout(6000);
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  const cardURL = base + "/#demo/XR-005";
  const waiting = page.getByRole("status").filter({ hasText: "Аудит ждёт независимого наблюдения" });
  const original = readFileSync(reportPath, "utf8");
  const updatedReport = JSON.parse(original);
  updatedReport.rules = [{ id: "common-style:STYLE-001", result: "checked" }];
  for (const width of [390, 1280]) {
    writeFileSync(reportPath, original);
    await page.setViewportSize({ width, height: 840 });
    await page.goto(cardURL);
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await waiting.waitFor();
    const text = await waiting.innerText();
    for (const value of ["STYLE-001", "handler.go:17#publishResult", "writes", "Отрицательный контроль наблюдения отклонён",
      "Закрыто целей 3 из 5", "Подпроверок с ограничением 2", "Подпроверок с отказом наблюдения 1",
      "agentctl attest XR-005 --required"]) {
      assert.ok(text.includes(value), text);
    }
    assert.ok(await waiting.evaluate((el) => {
      const box = el.getBoundingClientRect();
      return box.left >= 0 && box.right <= window.innerWidth && el.scrollWidth <= el.clientWidth;
    }), `статус выходит за границу экрана при ширине ${width}`);
    writeFileSync(reportPath, JSON.stringify(updatedReport));
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await waiting.waitFor({ state: "hidden" });
    const title = page.getByRole("textbox", { name: "заголовок задачи XR-005" });
    assert.equal(await title.inputValue(), "Задача в работе");
  }
} finally {
  await browser.close();
}
