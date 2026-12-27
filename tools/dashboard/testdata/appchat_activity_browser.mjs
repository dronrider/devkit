import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, sid, token, width, long] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });

try {
  const context = await browser.newContext({ viewport: { width: Number(width), height: 770 } });
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const page = await context.newPage();
  page.setDefaultTimeout(6500);
  const prefix = "#cpin .cslot:not(.off) ";
  const row = page.locator(prefix + ".busyrow");
  const feed = page.locator(prefix + ".chatfeed");
  const field = page.locator(prefix + "textarea.csay");
  const ring = page.locator(prefix + ".ringwrap");
  const comet = ring.locator(".comet");
  const step = ring.getByText("Сверить показания", { exact: true });

  const advance = async (stage) => {
    const response = await context.request.post(base + "/__activity/" + stage);
    assert.equal(response.status(), 204, await response.text());
  };
  const assertMotion = (running) => comet.evaluate((node, running) => {
    if (node.getAnimations().some(animation => animation.playState === "running") !== running) {
      throw new Error("ожидаемое движение дуги: " + running);
    }
  }, running);
  const readLayout = () => page.evaluate(prefix => {
    const rect = (selector) => {
      const { left, top, right, bottom } = document.querySelector(prefix + selector).getBoundingClientRect();
      return { left, top, right, bottom };
    };
    return {
      feed: rect(".chatfeed"),
      row: rect(".busyrow"),
      field: rect(".csay"),
      scroll: document.querySelector(prefix + ".chatfeed").scrollTop,
    };
  }, prefix);

  await page.addInitScript(() => localStorage.setItem("devkit.poll.pulse", "150"));
  const firstAction = "Bash: git status --short";
  const longAction = "Bash: " + long;
  await page.route(base + "/api/projects/demo/chats/" + sid + "/status", async route => {
    await feed.getByText("Сообщение из истории №44", { exact: true }).waitFor();
    await route.continue();
  }, { times: 1 });
  await page.goto(base + "/#demo/chat/" + sid);
  await row.waitFor();
  await comet.waitFor({ state: "attached" });
  await assertMotion(true);
  const angle = await comet.evaluate(node => getComputedStyle(node).transform);
  await page.waitForFunction(({ selector, angle }) =>
    getComputedStyle(document.querySelector(selector)).transform !== angle, { selector: prefix + ".comet", angle });
  console.log("Подсветка движется во время хода");
  await row.getByText(firstAction, { exact: true }).waitFor();

  await ring.locator("button").press("Enter");
  await step.waitFor();
  await page.keyboard.press("Escape");
  await step.waitFor({ state: "hidden" });
  const originalComet = await comet.elementHandle();

  await feed.getByText("Сообщение из истории №44", { exact: true }).waitFor();
  await feed.evaluate(node => {
    if (node.scrollHeight - node.clientHeight < 300) throw new Error("мало истории для прокрутки");
    node.dispatchEvent(new WheelEvent("wheel"));
    node.scrollTop = Math.round((node.scrollHeight - node.clientHeight) / 2);
  });
  const before = await readLayout();
  assert(before.scroll > 0);
  assert(before.feed.bottom <= before.row.top && before.row.bottom <= before.field.top);
  assert(before.row.left >= 0 && before.row.right <= Number(width));
  assert(before.field.bottom <= 770);

  await advance("action");
  const action = row.getByText(longAction, { exact: true });
  await action.waitFor();
  assert.equal(await action.getAttribute("title"), longAction);
  assert(await action.evaluate(node => node.scrollWidth > node.clientWidth), "длинная команда не сокращена");
  assert.deepEqual(await readLayout(), before, "длинное действие изменило раскладку или место чтения");
  assert.equal(await comet.evaluate((node, original) => node === original, originalComet), true,
    "опрос заменил дугу и сбросил анимацию");
  await field.click();
  await page.keyboard.type("draft");
  assert.equal(await field.inputValue(), "draft");
  assert.equal((await readLayout()).scroll, before.scroll);
  console.log("Длинное действие обновилось без сдвига, поле принимает ввод");

  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.waitForFunction(selector => getComputedStyle(document.querySelector(selector)).animationName === "none",
    prefix + ".comet");
  await assertMotion(false);
  await row.getByText(longAction, { exact: true }).waitFor();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await assertMotion(true);

  await advance("waiting");
  await row.waitFor({ state: "hidden" });
  await assertMotion(false);
  await advance("resumed");
  await row.getByText(longAction, { exact: true }).waitFor();
  await assertMotion(true);

  await advance("finished");
  await row.waitFor({ state: "hidden" });
  await assertMotion(false);
  await ring.locator("button").press("Enter");
  await step.waitFor();
  assert.equal(await field.inputValue(), "draft");
  console.log("Уменьшение движения, ожидание, возобновление и завершение проверены");
} finally {
  await browser.close();
}
