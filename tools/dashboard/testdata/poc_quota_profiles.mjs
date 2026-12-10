import assert from "node:assert/strict";
import { test } from "node:test";
import { allByClass, appPathArg, dump, focusDrop, makeSandbox, settle } from "./poc_dom.mjs";

const active = { name: "active", enabled: true };
const missing = { name: "missing", enabled: true };
const paused = { name: "paused", enabled: false };
const snapshots = [
  { name: "active", age: "2м", buckets: [] },
  { name: "paused", age: "3ч", buckets: [] },
  { name: "unlisted", age: "4ч", buckets: [] },
];
const disabled = {
  harnesses: [{ name: "active", auto: false }, { name: "missing" }],
  quota_profiles: [active, missing, paused],
};
const enabled = {
  harnesses: [...disabled.harnesses, { name: "paused" }],
  quota_profiles: [active, missing, { ...paused, enabled: true }],
};
const initial = ["active", "missing", "unlisted"];

async function screen(readHarnesses) {
  focusDrop();
  const { sandbox, byId } = makeSandbox(appPathArg(), (path) => {
    if (path === "/api/harnesses") return readHarnesses();
    if (path === "/api/quota") return {
      harnesses: snapshots, fail: { reason: "снимок не обновился", detail: "причина отказа" },
    };
    return {};
  });
  const getById = sandbox.document.getElementById;
  sandbox.document.getElementById = (id) => id === "quota-card"
    ? byId.get("groups")?.children.find((node) => node.id === id) || null
    : getById(id);
  await settle();
  const box = byId.get("quota");
  return { sandbox, box, names: () => allByClass(box, "qsub").map((n) => n.textContent) };
}

test("снимок скрывается при отключении и возвращается при включении", async () => {
  let layout = disabled;
  const { sandbox, box, names } = await screen(() => layout);
  assert.deepEqual(names(), initial);
  assert.match(dump(box), /снимка нет: остаток неизвестен/);

  layout = { harnesses: [], quota_profiles: null, note: "agentctl не ответил" };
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

test("поздний ответ не возвращает отключённую подписку", async () => {
  let layout = enabled;
  const pending = [];
  const { sandbox, names } = await screen(() => layout);
  layout = new Promise((resolve) => pending.push(resolve));
  await sandbox.loadHarnesses();
  layout = new Promise((resolve) => pending.push(resolve));
  await sandbox.loadHarnesses();
  pending[1](disabled);
  await settle();
  assert.deepEqual(names(), initial);
  pending[0](enabled);
  await settle();
  assert.deepEqual(names(), initial);
  assert.deepEqual(Array.from(sandbox.harnesses(), (h) => h.name), ["active", "missing"]);
});

test("сетевой сбой оставляет квоту и выбор ручного запуска", async () => {
  let offline = false;
  const { sandbox, names } = await screen(() =>
    offline ? Promise.reject(new Error("сеть недоступна")) : disabled);
  offline = true;
  await sandbox.loadHarnesses();
  await settle();
  assert.deepEqual(names(), initial);
  assert.deepEqual(Array.from(sandbox.harnesses(), (h) => h.name), ["active", "missing"]);
});

for (const { title, before, after, failure } of [
  {
    title: "более новый сетевой сбой не отбрасывает отключение",
    before: enabled,
    after: disabled,
    failure: () => Promise.reject(new Error("сеть недоступна")),
  },
  {
    title: "более новый отказ agentctl не отбрасывает включение",
    before: disabled,
    after: enabled,
    failure: () => ({ harnesses: [], quota_profiles: null, note: "agentctl не ответил" }),
  },
]) {
  test(title, async () => {
    let read = () => before;
    const { sandbox, names } = await screen(() => read());
    const launchNames = () => Array.from(sandbox.harnesses(), (h) => h.name);
    let respond;
    const pending = new Promise((resolve) => { respond = resolve; });
    read = () => pending;
    await sandbox.loadHarnesses();

    read = failure;
    await sandbox.loadHarnesses();
    await settle();
    const launchAfterFailure = launchNames();

    respond(after);
    await settle();
    assert.deepEqual(names(), after === disabled ? initial : ["active", "missing", "paused", "unlisted"]);
    assert.deepEqual(launchAfterFailure, before.harnesses.map((h) => h.name));
    assert.deepEqual(launchNames(), after.harnesses.map((h) => h.name));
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
