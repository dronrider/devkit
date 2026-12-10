import assert from "node:assert/strict";
import { test } from "node:test";
import { allByClass, appPathArg, byClass, dump, focusDrop, makeSandbox, settle } from "./poc_dom.mjs";

const active = { name: "active", enabled: true };
const missing = { name: "missing", enabled: true };
const paused = { name: "paused", enabled: false };
const snapshots = [
  { name: "active", age: "2м", buckets: [] },
  { name: "paused", age: "3ч", buckets: [] },
  { name: "unlisted", age: "4ч", buckets: [] },
];
const disabled = {
  harnesses: [
    { name: "active", auto: false, models: [{ tier: "pro", model: "active-pro" }] },
    { name: "missing" },
  ],
  quota_profiles: [active, missing, paused],
};
const enabled = {
  harnesses: [...disabled.harnesses, { name: "paused" }],
  quota_profiles: [active, missing, { ...paused, enabled: true }],
};
const initial = ["active", "missing", "unlisted"];
const withPaused = ["active", "missing", "paused", "unlisted"];
const agentctlFailure = { harnesses: [], quota_profiles: null, note: "agentctl не ответил" };

async function screen(readHarnesses, { hash, quotaReady } = {}) {
  focusDrop();
  const quota = { harnesses: snapshots, fail: { reason: "снимок не обновился", detail: "причина отказа" } };
  const { sandbox, byId, timers } = makeSandbox(appPathArg(), (path) => {
    if (path === "/api/projects") return { projects: [{ name: "demo" }] };
    if (path === "/api/harnesses") return readHarnesses();
    if (path === "/api/quota") return quotaReady ? quotaReady.then(() => quota) : quota;
    return {};
  }, { hash });
  const getById = sandbox.document.getElementById;
  sandbox.document.getElementById = (id) => id === "quota-card"
    ? byId.get("groups")?.children.find((node) => node.id === id) || null
    : getById(id);
  await settle();
  const box = byId.get("quota");
  return { sandbox, box, timers, names: () => allByClass(box, "qsub").map((n) => n.textContent) };
}

test("прямой вход показывает снимки формы до ответа профилей", async () => {
  let releaseHarness;
  const pending = new Promise((resolve) => { releaseHarness = resolve; });
  const { sandbox, box, names } = await screen(() => pending, { hash: "#demo/new/task" });

  assert.deepEqual(names(), ["active", "paused", "unlisted"]);
  assert.match(dump(box), /снимок 3ч назад/);

  sandbox.location.hash = "";
  const home = sandbox.refresh();
  await settle();
  assert.deepEqual(names(), []);
  assert.match(dump(box), /снимки читаются/);

  releaseHarness(disabled);
  await home;
  await settle();
  assert.deepEqual(names(), initial);
});

test("главная фильтрует снимки, когда профили пришли первыми", async () => {
  let releaseQuota;
  const quotaReady = new Promise((resolve) => { releaseQuota = resolve; });
  const { sandbox, names } = await screen(() => disabled, { quotaReady });

  assert.deepEqual(Array.from(sandbox.harnesses(), (h) => h.name), ["active", "missing"]);
  assert.deepEqual(names(), []);
  releaseQuota();
  await settle();
  assert.deepEqual(names(), initial);
});

test("колонка фильтрует снимки только на главной", async () => {
  const { sandbox, box, names } = await screen(() => disabled);
  assert.deepEqual(names(), initial);

  const why = () => box.querySelector(".qwhy-b");
  sandbox.location.hash = "#demo/new/task";
  await sandbox.refresh();
  await settle();
  assert.match(dump(sandbox.document.getElementById("groups")), /Завести задачу/);
  assert.deepEqual(names(), withPaused);
  assert.match(dump(box), /снимок 3ч назад/);
  why().focus();

  sandbox.location.hash = "";
  await sandbox.refresh();
  await settle();
  assert.deepEqual(names(), initial);
  assert.ok(sandbox.document.activeElement === why(), "возврат сбросил фокус в колонке");
});

function runMenu(sandbox) {
  const action = sandbox.rowAction("demo", { id: "XR-001", title: "Задача" }, "backlog");
  byClass(action, "rdots").handlers.click({ stopPropagation() {} });
  return byClass(action, "rmenu");
}

test("снимок скрывается при отключении и возвращается при включении", async () => {
  let layout = disabled;
  const { sandbox, box, names } = await screen(() => layout);
  assert.deepEqual(names(), initial);
  assert.match(dump(box), /снимка нет: остаток неизвестен/);

  layout = agentctlFailure;
  await sandbox.loadHarnesses();
  await settle();
  await sandbox.refreshQuota();
  assert.deepEqual(names(), initial);

  layout = enabled;
  await sandbox.loadHarnesses();
  await settle();
  assert.deepEqual(names(), ["active", "missing", "paused", "unlisted"]);
  assert.match(dump(box), /снимок 3ч назад/);
});

test("поводы обновить список во время запроса ждут одного повторного чтения", async () => {
  const pending = [];
  let read = () => enabled;
  const { sandbox, names } = await screen(() => read());
  read = () => new Promise((resolve) => pending.push(resolve));
  await sandbox.loadHarnesses();
  await sandbox.loadHarnesses();
  await sandbox.loadHarnesses();
  assert.equal(pending.length, 1, "следующий запрос может обогнать первый по дороге к серверу");

  pending[0](enabled);
  await settle();
  assert.equal(pending.length, 2, "пропущено повторное чтение");
  pending[1](disabled);
  await settle();
  assert.equal(pending.length, 2, "поводы обновиться породили лишние запросы");
  assert.deepEqual(names(), initial);
  assert.deepEqual(Array.from(sandbox.harnesses(), (h) => h.name), ["active", "missing"]);
});

for (const { kind, reply, note } of [
  { kind: "отказ agentctl", reply: agentctlFailure, note: agentctlFailure.note },
  { kind: "HTTP 503", reply: { raw: { status: 503, text: '{"error":"список недоступен"}' } },
    note: "список недоступен" },
]) {
  test(kind + " убирает ручной выбор и показывает причину, квота остаётся", async () => {
    let layout = disabled;
    const { sandbox, names } = await screen(() => layout);
    assert.match(dump(runMenu(sandbox)), /active-pro/);

    layout = reply;
    await sandbox.loadHarnesses();
    await settle();
    const after = runMenu(sandbox);
    assert.equal(allByClass(after, "hrow").length, 0, "меню предлагает модель из прежней раскладки");
    assert.deepEqual(allByClass(after, "mwhy").map((n) => n.textContent), [note]);
    assert.deepEqual(names(), initial);
  });
}

test("сетевой сбой оставляет квоту и выбор ручного запуска", async () => {
  let offline = false;
  const { sandbox, names } = await screen(() =>
    offline ? Promise.reject(new Error("сеть недоступна")) : disabled);
  offline = true;
  await sandbox.loadHarnesses();
  await settle();
  assert.deepEqual(names(), initial);
  assert.match(dump(runMenu(sandbox)), /active-pro/);
});

for (const stallBody of [false, true]) {
  const phase = stallBody ? "при чтении тела" : "до заголовков";
  test("если запрос завис " + phase + ", отмена даёт перечитать список", async () => {
    let layout = enabled;
    const { sandbox, timers, names } = await screen(() => layout);
    assert.deepEqual(names(), withPaused);
    layout = disabled;
    const fetch = sandbox.fetch;
    let reads = 0;
    let signal;
    let readingBody = false;
    sandbox.fetch = (path, init) => {
      if (path !== "/api/harnesses" || ++reads !== 1) return fetch(path, init);
      signal = init.signal;
      const pending = () => new Promise((_, reject) => {
        signal?.addEventListener("abort", () => reject(signal.reason), { once: true });
      });
      if (!stallBody) return pending();
      return Promise.resolve({
        ok: true, status: 200,
        text() {
          readingBody = true;
          return pending();
        },
      });
    };
    const timerStart = timers.length;
    await sandbox.loadHarnesses();
    await sandbox.loadHarnesses();
    await sandbox.loadHarnesses();
    await settle();
    assert.equal(reads, 1, "повтор обогнал незавершённый запрос");
    assert.equal(readingBody, stallBody);
    assert.deepEqual(names(), withPaused);
    const [deadline] = timers.slice(timerStart);
    assert.ok(deadline && deadline.ms > 0, "у чтения списка нет срока");
    deadline.fn();
    await settle();
    assert.ok(signal?.aborted, "срок не отменил запрос");
    assert.equal(reads, 2, "после отмены нужен один повтор");
    assert.deepEqual(names(), initial);
  });
}

for (const { title, failure, reject, before, after, expectedNames } of [
  { title: "после сетевого сбоя", failure: new Error("сеть недоступна"), reject: true,
    before: enabled, after: disabled, expectedNames: initial },
  { title: "после отказа agentctl", failure: agentctlFailure, reject: false,
    before: disabled, after: enabled, expectedNames: withPaused },
]) {
  test("повторное чтение проходит " + title, async () => {
    let read = () => before;
    const { sandbox, names } = await screen(() => read());
    let finish;
    read = () => new Promise((resolve, rejectRequest) => {
      finish = () => (reject ? rejectRequest(failure) : resolve(failure));
    });
    await sandbox.loadHarnesses();

    read = () => after;
    await sandbox.loadHarnesses();

    finish();
    await settle();
    assert.deepEqual(names(), expectedNames);
    assert.deepEqual(Array.from(sandbox.harnesses(), (h) => h.name), after.harnesses.map((h) => h.name));
  });
}

test("повтор списка сохраняет узел под фокусом, а смена списка возвращает фокус", async () => {
  let layout = disabled;
  const { sandbox, box, names } = await screen(() => layout);
  const why = () => allByClass(box, "qwhy-b")[0];
  const focused = why();
  focused.focus();

  layout = { ...disabled, harnesses: [{ name: "missing" }, { name: "active", auto: true }],
    quota_profiles: Array.from(disabled.quota_profiles).reverse() };
  await sandbox.loadHarnesses();
  await settle();
  assert.ok(sandbox.document.activeElement === focused);
  assert.ok(why() === focused, "повтор списка заменил кнопку");

  layout = enabled;
  await sandbox.loadHarnesses();
  await settle();
  assert.deepEqual(names(), ["active", "missing", "paused", "unlisted"]);
  assert.ok(sandbox.document.activeElement === why(), "смена списка сбросила фокус");
});

test("JSON null при первой загрузке оставляет снимки видимыми", async () => {
  const { names } = await screen(() => ({ raw: { status: 200, text: "null" } }));
  assert.deepEqual(names(), ["active", "paused", "unlisted"]);
});

test("пересборка главной возвращает фокус в карточке подписок", async () => {
  const { sandbox } = await screen(() => disabled);
  const why = () => sandbox.document.getElementById("quota-card").querySelector(".qwhy-b");
  why().focus();
  await sandbox.renderHome([]);
  assert.ok(sandbox.document.activeElement === why(), "пересборка главной сбросила фокус");
});
