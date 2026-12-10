import assert from "node:assert/strict";
import { allByClass, appPathArg, dump, makeSandbox, settle } from "./poc_dom.mjs";

const active = { name: "active", enabled: true };
const missing = { name: "missing", enabled: true };
const snapshots = [
  { name: "active", age: "2м", buckets: [] },
  { name: "paused", age: "3ч", buckets: [] },
  { name: "unlisted", age: "4ч", buckets: [] },
];
let layout = {
  harnesses: [{ name: "active", auto: false }, { name: "missing" }],
  quota_profiles: [active, missing, { name: "paused", enabled: false }],
};
const { sandbox, byId } = makeSandbox(appPathArg(), (path) => {
  if (path === "/api/harnesses") return layout;
  if (path === "/api/quota") return { harnesses: snapshots };
  return {};
});

await settle();
const box = byId.get("quota");
const names = () => allByClass(box, "qsub").map((n) => n.textContent);
const initial = ["active", "missing", "unlisted"];
assert.deepEqual(names(), initial);
assert.match(dump(box), /снимка нет: остаток неизвестен/);

layout = { harnesses: [], quota_profiles: null, note: "agentctl не ответил" };
await sandbox.loadHarnesses();
await settle();
await sandbox.refreshQuota();
assert.deepEqual(names(), initial);

layout = {
  harnesses: [{ name: "active", auto: false }, { name: "paused" }],
  quota_profiles: [active, missing, { name: "paused", enabled: true }],
};
await sandbox.loadHarnesses();
await settle();
assert.deepEqual(names(), ["active", "missing", "paused", "unlisted"]);
assert.match(dump(box), /снимок 3ч назад/);
