import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, sid, token, thread, turn, action] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });

try {
  const context = await browser.newContext({ viewport: { width: 390, height: 770 } });
  assert.equal((await context.request.post(base + "/api/login", { data: { token } })).status(), 200);
  const statusURL = base + "/api/projects/demo/chats/" + sid + "/status";
  const notice = async (threadId, activeFlags, turnId) => {
    const response = await context.request.post(base + "/__task_activity", {
      data: { threadId, turnId, status: { type: "active", activeFlags } },
    });
    assert.equal(response.status(), 204, await response.text());
  };
  const status = async (waiting) => {
    const response = await context.request.get(statusURL);
    assert.equal(response.status(), 200);
    const result = await response.json();
    assert.equal(result.turnId, turn);
    assert.equal(result.busy, true, "ход конвейера потерял занятость");
    assert.equal(result.canInterrupt, false, "разрешилась отдельная остановка хода");
    assert.equal(Boolean(result.waitingForUser), waiting, "ожидание рабочего хода в /status");
    assert.equal(result.status, waiting ? "ждёт ответа" : "ход идёт");
  };

  const page = await context.newPage();
  page.setDefaultTimeout(6500);
  const root = "#cpin .cslot:not(.off) ";
  const row = page.locator(root + ".busyrow");
  const command = row.getByText("Bash: " + action, { exact: true });
  const motion = (name) => page.waitForFunction(({ selector, name }) => {
    const comet = document.querySelector(selector);
    return comet && getComputedStyle(comet).animationName === name;
  }, { selector: root + ".comet", name });

  await page.goto(base + "/#demo/chat/" + sid);
  await command.waitFor();
  await motion("ringrun");
  await notice("other-thread", ["waitingOnUserInput"], turn);
  await status(false);
  await notice(thread, ["waitingOnUserInput"], "other-turn");
  await status(false);

  await notice(thread, ["waitingOnUserInput"]);
  await status(true);
  await row.waitFor({ state: "hidden" });
  await motion("none");
  await notice("other-thread", []);
  await status(true);

  await notice(thread, []);
  await status(false);
  await command.waitFor();
  await motion("ringrun");
  console.log("Рабочий ход сохраняет занятость. Своя команда видна до ожидания и после возобновления, чужие события пропущены.");
} finally {
  await browser.close();
}
