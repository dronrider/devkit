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
  const chatURL = base + "/api/projects/demo/chats/" + sid;
  const statusURL = chatURL + "/status";
  const thinking = row.getByText("думает", { exact: true });

  const holdStatus = async (fetchFirst = false) => {
    let capture, release;
    const captured = new Promise(resolve => { capture = resolve; });
    const released = new Promise(resolve => { release = resolve; });
    await page.route(statusURL, async route => {
      const response = fetchFirst ? await route.fetch() : null;
      capture(response);
      await released;
      if (response) await route.fulfill({ response });
      else await route.continue();
    }, { times: 1 });
    return { response: await captured, release };
  };
  const betweenPolls = async (change) => {
    const held = await holdStatus();
    let observed;
    try {
      await change();
      observed = page.waitForResponse(statusURL);
    } finally {
      held.release();
    }
    assert.equal((await (await observed).json()).busy, true);
  };
  const statusWhen = (condition) => page.waitForResponse(async response =>
    response.url() === statusURL && response.ok() && condition(await response.json()));
  const recordActions = () => row.evaluateHandle(node => {
    const actions = [];
    const observer = new MutationObserver(() => {
      if (!node.hidden) actions.push(node.querySelector(".bword").textContent);
    });
    observer.observe(node, { attributes: true, attributeFilter: ["hidden"] });
    observer.observe(node.querySelector(".bword"), { childList: true });
    return { actions, observer };
  });
  const stopRecording = (recording) => recording.evaluate(({ actions, observer }) => {
    observer.disconnect();
    return actions;
  });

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
  await page.route(statusURL, async route => {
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

  await betweenPolls(async () => {
    await advance("finished");
    const response = await context.request.post(chatURL + "/say", { data: { text: "Ход из другой вкладки" } });
    assert.ok(response.ok(), await response.text());
  });
  await thinking.waitFor().catch(error => {
    throw new Error("после смены хода между опросами плашка оставила прежнюю команду", { cause: error });
  });
  assert.equal(await field.inputValue(), "draft");

  await advance("late");
  await feed.getByText("echo старая команда", { exact: true }).first().waitFor({ state: "attached" });
  assert(await thinking.isVisible(), "запоздалая команда прежнего хода заменила текущее действие");
  await advance("next-action");
  await row.getByText("Bash: echo новая команда", { exact: true }).waitFor();

  const oldStatus = await holdStatus(true);
  try {
    const old = await oldStatus.response.json();
    assert(old.busy && old.turnId, "отложенный ответ получен от прежнего хода");
    await advance("finished");
    const sent = page.waitForResponse(chatURL + "/say");
    await field.fill("Ход из открытой панели");
    await page.locator(prefix + ".csend").click();
    assert(await thinking.isVisible(), "отправка оставила команду закончившегося хода");
    assert((await sent).ok());

    const recording = await recordActions();
    const current = statusWhen(status => status.busy && status.turnId && status.turnId !== old.turnId);
    oldStatus.release();
    await current;
    assert(!(await stopRecording(recording)).includes("Bash: echo новая команда"),
      "устаревший /status вернул действие прежнего хода");
    assert(await thinking.isVisible(), "после ответа нового хода строка потеряла текущее действие");
    console.log("Запоздалый ответ /status отброшен, опрос нового хода продолжился");
  } finally {
    oldStatus.release();
  }

  await advance("next-action");
  await row.getByText("Bash: echo новая команда", { exact: true }).waitFor();
  const beforeClose = await holdStatus(true);
  try {
    assert((await beforeClose.response.json()).busy);
    await page.locator(prefix + ".chead .nx").click();
    await page.locator("#cpanel").waitFor({ state: "hidden" });
    await advance("finished");

    const reopened = statusWhen(status => !status.busy);
    await page.evaluate(sid => { location.hash = "#demo/chat/" + sid; }, sid);
    await reopened;
    await row.waitFor({ state: "attached" });
    const recording = await recordActions();
    const idle = statusWhen(status => !status.busy);
    beforeClose.release();
    await idle;
    assert.deepEqual(await stopRecording(recording), [], "ответ до закрытия оживил завершённый ход");
    await row.waitFor({ state: "hidden" });
    await assertMotion(false);
  } finally {
    beforeClose.release();
  }

  await ring.locator("button").press("Enter");
  await step.waitFor();
  console.log("Уменьшение движения, ожидание, возобновление и завершение проверены");
  console.log("Смена хода между опросами, запоздалое событие и ручная отправка проверены");
} finally {
  await browser.close();
}
