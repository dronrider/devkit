import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const [base, executablePath, token, initial, task] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const context = await browser.newContext();
  const login = await context.request.post(base + "/api/login", { data: { token } });
  assert.equal(login.status(), 200);
  const page = await context.newPage();
  const slot = page.locator("#cpin .cslot:not(.off)");
  const input = slot.locator("textarea.csay");
  const plus = slot.getByRole("button", { name: "Новый чат", exact: true });
  await page.goto(base + "/#demo/chat/" + initial);
  await input.waitFor();

  let historyRequests = 0;
  let releaseHistory;
  const historyGate = new Promise((resolve) => { releaseHistory = resolve; });
  await page.route("**/api/projects/*/chats**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "GET" && url.pathname.endsWith("/chats") &&
        url.searchParams.get("models") !== "1") {
      historyRequests++;
      await historyGate;
    }
    await route.continue();
  });

  async function createBlank(project, id) {
    const response = await context.request.post(base + "/api/projects/" + project + "/chats/blank",
      { data: { model: "sonnet", id } });
    assert.equal(response.status(), 200);
    return (await response.json()).id;
  }

  async function measure(taskID = "", project = "demo") {
    const fromTask = Boolean(taskID);
    if (fromTask) await plus.click();
    const previous = new URL(page.url()).hash;
    await page.evaluate((menu) => {
      window.blankLatency = null;
      document.addEventListener("click", (event) => {
        const selector = menu ? ".cdmenu .cdrow" : 'button[aria-label="Новый чат"]';
        if (!event.target.closest(selector)) return;
        const started = performance.now();
        document.addEventListener("focusin", (focus) => {
          if (!focus.target.matches("#cpin .cslot:not(.off) textarea.csay")) return;
          const field = focus.target;
          const focused = performance.now() - started;
          requestAnimationFrame(() => requestAnimationFrame(() => {
            window.blankLatency = {
              focused, painted: performance.now() - started,
              ready: document.activeElement === field && !field.disabled &&
                field.getBoundingClientRect().height > 0,
            };
          }));
        }, { once: true });
      }, { once: true, capture: true });
    }, fromTask);
    const action = fromTask ? slot.getByText("Чат задачи " + taskID, { exact: true }) : plus;
    const created = page.waitForResponse((resp) =>
      resp.url().endsWith("/chats/blank") && resp.request().method() === "POST", { timeout: 5000 });
    await action.click();
    const response = await created;
    assert.equal(response.status(), 200);
    const record = await response.json();
    assert.equal(record.task, taskID);
    assert.equal(new URL(response.url()).pathname, "/api/projects/" + project + "/chats/blank");
    await page.waitForFunction(() => window.blankLatency !== null, null, { timeout: 5000 });
    const measured = await page.evaluate(() => window.blankLatency);
    assert.ok(measured.ready, "поле ввода видно, доступно и получило фокус");
    assert.notEqual(new URL(page.url()).hash, previous);
    const addr = project === "demo" ? record.id : project + "~" + record.id;
    assert.equal(new URL(page.url()).hash, "#demo/chat/" + addr);
    assert.equal(await input.inputValue(), "");
    assert.equal(historyRequests, 0, "до поля ввода истории не запрашивались");
    return measured;
  }

  const measurements = [];
  try {
    for (let i = 0; i < 5; i++) measurements.push(await measure());
    await createBlank("demo", "XR-997");
    const historyResponse = page.waitForResponse((resp) =>
      resp.url().includes("/chats?all=1&days="), { timeout: 10000 });
    await slot.locator(".cdpick").click();
    await slot.getByRole("textbox", { name: "Поиск чата" }).waitFor();
    const newRow = slot.locator(".cdrows .cdrow").getByText("XR-997", { exact: true });
    assert.equal(await newRow.count(), 0, "строки из другой вкладки ещё нет в памяти панели");
    releaseHistory();
    assert.equal((await historyResponse).status(), 200);
    await newRow.waitFor();
    assert.equal(historyRequests, 1, "при открытии меню загружен список");
  } finally {
    releaseHistory();
  }
  await page.goto(base + "/#demo/chat/" + task);
  await slot.locator(".cdtask").getByText("XR-001", { exact: true }).waitFor();
  historyRequests = 0;
  const taskMeasurement = await measure("XR-001");
  const draftSent = page.waitForResponse((resp) =>
    resp.url().endsWith("/draft") && resp.request().method() === "POST", { timeout: 8000 });
  await input.fill("текст переживает перезагрузку");
  assert.equal((await draftSent).status(), 200);
  const clean = await browser.newContext();
  const cleanLogin = await clean.request.post(base + "/api/login", { data: { token } });
  assert.equal(cleanLogin.status(), 200);
  const reopened = await clean.newPage();
  await reopened.goto(page.url());
  await reopened.waitForFunction(() => document.querySelector("#cpin .cslot:not(.off) textarea.csay")?.value ===
    "текст переживает перезагрузку");

  const foreign = await createBlank("other", "XR-002");
  await page.goto(base + "/#demo/chat/other~" + foreign);
  const foreignTask = slot.locator(".cdtask").getByText("XR-002", { exact: true });
  await foreignTask.waitFor();
  historyRequests = 0;
  await measure("XR-002", "other");
  await page.reload();
  await foreignTask.waitFor();
  const ms = (values, key) => values.map((value) => value[key].toFixed(1)).join(", ");
  console.log("Свободный чат, фокус (мс): " + ms(measurements, "focused"));
  console.log("Свободный чат, кадр (мс): " + ms(measurements, "painted"));
  console.log("Чат задачи, фокус и кадр (мс): " + ms([taskMeasurement], "focused") +
    ", " + ms([taskMeasurement], "painted"));
} finally {
  await browser.close();
}
