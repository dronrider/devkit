import { appPathArg, byClass, dump, fail, makeSandbox, settle } from "./poc_dom.mjs";

const row = { id: "XR-1", title: "Смешанная приёмка", accept: "mixed" };
const requests = [];
const note = "Закрытие записано локально. Отправка доски не прошла.";
const { sandbox } = makeSandbox(appPathArg(), (path, init) => {
  if (path.endsWith("/runs") && init?.method === "POST") {
    requests.push(JSON.parse(init.body));
    return { id: row.id, kind: "close", message: "задача закрыта", note };
  }
  if (path === "/api/projects") return { projects: [{ name: "demo", works: [] }] };
  if (path.endsWith("/board")) return { board: { sections: [{ key: "check", rows: [row] }] }, works: [] };
  if (path === "/api/harnesses") return { harnesses: [] };
  if (path.includes("/chats")) return { chats: [], models: [] };
  return {};
});

await settle();
const list = byClass(sandbox.rowAction("demo", row, "check"), "rmain");
const form = sandbox.taskActions("demo", row.id, { ...row, sect: "check" })
  .map((node) => byClass(node, "btn-acc")).find(Boolean);
for (const [place, button] of [["строка", list], ["карточка", form]]) {
  if (!button) fail("кнопка «Проверить» не найдена, " + place);
  requests.length = 0;
  button.handlers.click({ stopPropagation: () => {} });
  await settle();
  if (requests.length !== 1 || requests[0].id !== row.id || requests[0].intent !== "check") {
    fail("кнопка не передала подтверждение приёмки, " + place + ": " + JSON.stringify(requests));
  }
  if (!dump(sandbox.document.getElementById("flashes")).includes(note)) {
    fail("кнопка скрыла предупреждение о записи доски, " + place);
  }
}
console.log("Кнопки списка и карточки передают подтверждение смешанной приёмки и показывают предупреждение");
