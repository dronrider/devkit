// Стенд чата цели (DK-938).
//
// Живой случай: цель DK-902 шла циклом, человек нажал кнопку чата на форме цели
// и попал во вчерашний груминг той же задачи. Над лентой стоял чужой заголовок
// и красная плашка «разговор остановлен», а реплика отсюда подняла бы резюм
// мёртвой сессии и до «Входящих» цели не доехала бы.
//
// Предмет стенда:
//   чат идущего витка (скрытая запись с полем goal) шлёт реплику ручкой цели
//   во «Входящие», а не в /say живой сессии: виток это `claude -p`, и резюм
//   поднял бы второго агента рядом с ним;
//   адрес цели при стоящем цикле чужой груминг не выбирает, шапка называет
//   задачу, а первая реплика поднимает сессию с привязкой к цели через
//   POST /chats, как у задачи (DK-1009);
//   идущий цикл при мёртвом витке узнаётся работой цели, а не живостью
//   транскрипта: замок жив, и реплика идёт той же ручкой, а вторая сессия
//   рядом не поднимается (DK-1009);
//   над полем ввода не стоит плашки ни в одном виде, и пустая коробка
//   исходящих остаётся без слов (DK-957);
//   чат человека о цели остаётся своим разговором, и реплика ему идёт в сессию.
//
// Зовётся: node testdata/poc_goalchat.mjs static/app.js

import { makeSandbox, settle, tag, deepBtn, dump, fail, appPathArg } from "./poc_dom.mjs";

const app = appPathArg();

const board = { prefix: "XR", sections: [{ key: "in-progress", rows: [
  { id: "XR-100", title: "Цель: пробный цикл", sect: "in-progress", run_chat: "7eaa707c-0000-4000-8000-000000000001" },
  { id: "XR-7", title: "задача, которую трогал виток", sect: "in-progress" },
] }] };
const models = [{ model: "opus", tier: "pro", harness: "claude-code", default: true }];
const chats = [
  // Виток цикла: запись скрытая, трогал он чужую задачу, а цель называет сам.
  { id: "7eaa707c-0000-4000-8000-000000000001", project: "demo", title: "Цикл цели XR-100", state: "live", idle: false,
    hidden: true, goal: "XR-100", tasks: ["XR-7"], mtime: "2026-09-11T12:00:00+03:00" },
  // Вчерашний груминг той же задачи: его и открывала кнопка.
  { id: "ba1e0826-0000-4000-8000-000000000002", project: "demo", title: "Разбор и груминг задачи XR-100", state: "dead",
    tasks: ["XR-100"], mtime: "2026-09-10T12:00:00+03:00" },
  // Разговор человека о цели: живой, свой, без поля goal.
  { id: "cccc3333-0000-4000-8000-000000000003", project: "demo", title: "разговор о цели", state: "live", idle: true,
    tasks: ["XR-100"], mtime: "2026-09-11T11:00:00+03:00" },
];

// Всё, что панель отправила или прочитала: по этому и судит стенд.
const posts = [];
const reads = [];
let live = true;
let history = [];
const olderTurn = "adad1212-1212-4212-8212-121212121212";
const latestTurn = "aeae1212-1212-4212-8212-121212121212";
const rejectedTurn = "acac1212-1212-4212-8212-121212121212";
const emptyTurn = "afaf1212-1212-4212-8212-121212121212";
const missingTurn = "baba1212-1212-4212-8212-121212121212";
const missing = { raw: { status: 404, text: JSON.stringify({ error: "транскрипта нет" }) } };
let delayedMissing = null;
let recovered = false;
let latestFailure = "";

const { sandbox } = makeSandbox(app, (path, init) => {
  const p = String(path);
  const way = init && init.method ? init.method : "GET";
  if (way === "POST") {
    posts.push({ path: p, body: init.body ? JSON.parse(init.body) : null });
    if (p.includes("/goals/")) {
      const text = init.body ? JSON.parse(init.body).text : "";
      return { id: "XR-100", line: "- 2026-09-11 12:00, из дашборда: " + text,
        message: "сообщение легло во «Входящие» файла цели XR-100" };
    }
    // Подъём сессии первой репликой: ручка называет имя tmux-сессии, по нему
    // панель и пришивает ленту к родившемуся диалогу.
    if (p.endsWith("/chats")) return { way: "new", tmux: "chat-XR-100-1", model: "opus" };
    return { way: "socket", pid: 1, where: "живая сессия" };
  }
  reads.push(p);
  if (p.endsWith("/tasks/XR-100/chat") && history.length) {
    return { id: "XR-100", chat: history.at(-1).chat, segments: history };
  }
  if (p.includes("/goals/")) return { id: "XR-100", pending: [], delivered: [], live };
  if (p.includes("/sessions/")) {
    const sid = p.slice(p.indexOf("/sessions/") + 10).split("?")[0];
    if (sid === missingTurn) return delayedMissing || missing;
    if (sid === rejectedTurn) {
      if (!recovered) return Promise.reject(new Error("сеть недоступна"));
      return { session: sid, items: [{ seq: 1, role: "assistant", text: "Сеть восстановилась" }], total: 1, start: true };
    }
    if (sid === latestTurn && latestFailure === "fetch") {
      return Promise.reject(new Error("сеть недоступна"));
    }
    if (sid === latestTurn && latestFailure === "503") {
      return { raw: { status: 503, text: "{}" } };
    }
    if (sid === emptyTurn) return { session: sid, items: [], total: 0, start: true };
    if (sid === olderTurn || sid === latestTurn) {
      const item = { seq: 1, role: "assistant",
        time: sid === olderTurn ? "2026-09-23T11:00:00Z" : "2026-09-24T11:00:00Z",
        text: sid === olderTurn ? "Прежний виток проверил первое решение" : "Последний виток закончил проверку" };
      return { session: sid, items: [item], total: 1, start: true };
    }
    return { session: sid, head: { id: sid }, items: [], total: 0 };
  }
  if (p.includes("/chats")) return { chats, models, days: 3, older: false };
  if (p.endsWith("/board")) return { board, works: [] };
  return {};
});
await settle();

const say = (panel, text) => {
  tag(panel, "TEXTAREA").value = text;
  deepBtn(panel, "Отправить").handlers.click({ stopPropagation: () => {} });
};
const sent = (from) => posts.slice(from);
const text = (node) => JSON.stringify(dump(node));

// --- кейс 1-2: цикл жив, кнопка открыла его виток по sid ---
const works = [{ id: "XR-100", kind: "goal", via: "tmux", session: "7eaa707c-0000-4000-8000-000000000001", live: "busy" }];
let st = await sandbox.chatState("demo", "7eaa707c-0000-4000-8000-000000000001", board, works);
if (st.sid !== "7eaa707c-0000-4000-8000-000000000001" || !st.entry) fail("чат витка не открылся по своему sid: " + JSON.stringify(st.sid));
if (st.task !== "XR-100") {
  fail("шапка витка ушла к чужой строке " + JSON.stringify(st.task) + ": цель называет поле goal");
}
let panel = sandbox.chatPanel("demo", st);
await settle();
// Плашки над полем ввода тут больше нет ни в одном виде (DK-957): человек
// читал её на каждой цели заново и закрывал крестиком.
if (text(panel).includes("Сообщение уйдёт агенту") || text(panel).includes("Идущий виток получит")) {
  fail("над полем живого витка вернулась плашка про доставку: " + text(panel));
}
if (text(panel).includes("разговор остановлен")) fail("живой виток нарисован остановленным");
let from = posts.length;
say(panel, "ответ на вопрос витка");
await settle();
let got = sent(from);
if (got.some((p) => p.path.includes("/say"))) {
  fail("реплика витку ушла в /say и подняла бы резюм второго агента: " + JSON.stringify(got));
}
const goalPost = got.find((p) => p.path === "/api/projects/demo/goals/XR-100/message");
if (!goalPost || goalPost.body.text !== "ответ на вопрос витка") {
  fail("реплика из чата витка не легла ручкой цели во «Входящие»: " + JSON.stringify(got));
}

// --- кейс 3: цикл не идёт, первая реплика поднимает сессию цели ---
// Живого разговора о цели нет, есть только вчерашний груминг: его кнопка и
// открывала. Живой чат человека адрес цели выбрал бы законно (DK-446), его
// ведёт следующий кусок стенда.
live = false;
const human = chats.splice(2, 1)[0];
const readFrom = reads.length;
const from0 = posts.length;
st = await sandbox.chatState("demo", "XR-100", board, []);
if (st.sid) fail("адрес цели выбрал чужой чат " + st.sid + ": реплика подняла бы его резюмом");
if (st.goal) fail("стоящая цель осталась на ручке «Входящих»: дверь ведёт дорогой задачи (DK-1009)");
panel = sandbox.chatPanel("demo", st);
await settle();
if (reads.slice(readFrom).some((p) => p.includes("/sessions/ba1e0826-0000-4000-8000-000000000002"))) {
  fail("панель цели читала ленту чужого груминга");
}
const head = text(sandbox.chatHead("demo", st));
if (head.includes("Разбор и груминг")) fail("шапка чата цели назвала чужой груминг: " + head);
// Стоящий цикл тоже не рисуется плашкой: сессию поднимает сама реплика.
if (text(panel).includes("Цикл цели не идёт") || text(panel).includes("Поднять виток")) {
  fail("над полем стоящей цели вернулась плашка с подъёмом витка: " + text(panel));
}
// Коробки исходящих у стоящей цели нет вовсе: очередь «Входящих» осталась за
// идущей оболочкой.
if (text(panel).includes("во «Входящих»")) {
  fail("пустые «Входящие» снова названы словами: " + text(panel));
}
// Открытие панели сессию не поднимает: до реплики на сервер не ушло ни одного
// POST (решение 7 LLD DK-430).
if (posts.length !== from0) fail("открытие панели цели само подняло сессию: " + JSON.stringify(posts.slice(from0)));
from = posts.length;
say(panel, "прочитай, когда поднимешься");
await settle();
got = sent(from);
const raise = got.find((p) => p.path === "/api/projects/demo/chats");
if (!raise || raise.body.id !== "XR-100" || raise.body.text !== "прочитай, когда поднимешься") {
  fail("первая реплика стоящей цели не подняла сессию с её привязкой: " + JSON.stringify(got));
}
if (got.some((p) => p.path.includes("/goals/"))) {
  fail("реплика стоящей цели всё ещё уходит во «Входящие»: " + JSON.stringify(got));
}

// --- кейс 4: замок жив, а транскрипт витка не живой ---
// Между ходами и на парковке вопросом `claude -p` кончился: живых чатов у цели
// нет, а цикл идёт и замок держит. Признак идущего цикла берётся у работы, а
// не у транскрипта, иначе дверь уходит дорогой задачи и поднимает вторую
// сессию рядом с циклом либо запирает поле вечной плашкой подъёма (DK-1009).
chats[0].state = "dead";
chats[0].idle = true;
for (const state of ["dead", "busy"]) {
  const run = [{ id: "XR-100", kind: "goal", via: "tmux",
    session: "7eaa707c-0000-4000-8000-000000000001", live: state }];
  st = await sandbox.chatState("demo", "XR-100", board, run);
  if (!st.goal) {
    fail("идущий цикл с мёртвым витком (live=" + state + ") не узнан: реплика уйдёт мимо него");
  }
  if (st.lift) fail("поле цели заперто плашкой подъёма при идущем цикле (live=" + state + ")");
  panel = sandbox.chatPanel("demo", st);
  await settle();
  if (text(panel).includes("сессия поднимается")) {
    fail("над полем идущего цикла встала плашка подъёма (live=" + state + "): " + text(panel));
  }
  from = posts.length;
  say(panel, "ответ на вопрос цикла");
  await settle();
  got = sent(from);
  if (got.some((p) => p.path.endsWith("/chats"))) {
    fail("реплика идущему циклу подняла вторую сессию рядом с ним (live=" + state + "): " +
      JSON.stringify(got));
  }
  const post = got.find((p) => p.path === "/api/projects/demo/goals/XR-100/message");
  if (!post || post.body.text !== "ответ на вопрос цикла") {
    fail("реплика идущему циклу не легла ручкой цели (live=" + state + "): " + JSON.stringify(got));
  }
}
chats[0].state = "live";
chats[0].idle = false;

// --- чат человека о цели остаётся своим разговором ---
// Цель ведут и живым чатом дашборда (DK-446): адрес цели выбирает его, и
// реплика идёт в его сессию.
chats.push(human);
st = await sandbox.chatState("demo", "XR-100", board, []);
if (st.sid !== human.id || st.goal) {
  fail("адрес цели не открыл живой чат человека о ней: " + JSON.stringify([st.sid, st.goal]));
}
st = await sandbox.chatState("demo", "cccc3333-0000-4000-8000-000000000003", board, works);
if (st.goal) fail("чат человека о цели принят за виток: реплика ушла бы мимо его сессии");
panel = sandbox.chatPanel("demo", st);
from = posts.length;
say(panel, "это мне, а не витку");
await settle();
got = sent(from);
if (!got.some((p) => p.path.includes("/chats/cccc3333-0000-4000-8000-000000000003/say"))) {
  fail("реплика в чат человека о цели ушла не в его сессию: " + JSON.stringify(got));
}

// regcheck:test-begin
// Два завершённых витка есть только в журнале назначений. Кнопка открывает
// архив, а отправка после перехода в новый разговор адресует цель (DK-1214).
chats.pop();
sandbox.closeChatLive();
history = [
  { chat: olderTurn, source: "работа", since: "2026-09-23T10:00:00", until: "2026-09-23T12:00:00" },
  { chat: rejectedTurn, source: "работа", since: "2026-09-23T12:00:00", until: "2026-09-24T10:00:00" },
  { chat: latestTurn, source: "работа", since: "2026-09-24T10:00:00", until: "2026-09-25T11:00:00" },
  { chat: emptyTurn, source: "работа", since: "2026-09-25T11:00:00", until: "2026-09-26T10:00:00" },
  { chat: missingTurn, source: "работа", since: "2026-09-26T10:00:00" },
];
from = posts.length;
const historyReads = reads.length;
st = await sandbox.chatState("demo", "XR-100", board, []);
panel = sandbox.chatPanel("demo", st);
await settle();
if (text(panel).includes("разговоров по задаче ещё не было")) {
  fail("цель с завершёнными витками показала пустую плашку: " + text(panel));
}
const errors = [];
if (!text(panel).includes("Последний виток закончил проверку")) {
  errors.push("сорванный виток заслонил последний виток с репликами");
}
if (st.sid || st.goal || posts.length !== from ||
    reads.slice(historyReads).some((p) => p.includes("?stream=1") || p.includes("/chats/" + latestTurn))) {
  fail("просмотр истории использовал живую ручку или адрес завершённого витка");
}
const select = tag(panel, "SELECT");
if (select.value !== "2") errors.push("выбрана дата сорванного витка: " + select.value);
select.value = "0";
select.handlers.change();
await settle();
if (!text(panel).includes("Прежний виток проверил первое решение") ||
    text(panel).includes("Последний виток закончил проверку")) {
  fail("выбор предыдущего отрезка не сменил историю: " + text(panel));
}
select.value = "1";
select.handlers.change();
await settle();
if (!text(panel).includes("Не удалось прочитать ленту") ||
    text(panel).includes("Последний виток закончил проверку")) {
  errors.push("ошибка чтения выбранного витка осталась без объяснения");
}
recovered = true;
deepBtn(panel, "Новый разговор").handlers.click();
deepBtn(panel, "История витков").handlers.click();
await settle();
if (!text(panel).includes("Сеть восстановилась")) {
  errors.push("повторное открытие истории не перечитало выбранный виток");
}
if (errors.length) fail(errors.join("\n"));

// При первом входе 404 и пустой 200 допускают выбор предыдущего витка.
// Временная ошибка читаемого витка оставляет его дату для повтора.
for (const failure of ["fetch", "503"]) {
  sandbox.closeChatLive();
  latestFailure = failure;
  const firstRead = reads.length;
  panel = sandbox.chatPanel("demo", st);
  await settle();
  const date = tag(panel, "SELECT");
  if (date.value !== "2" || !text(panel).includes("Не удалось прочитать ленту") ||
      reads.slice(firstRead).some((p) => p.includes(rejectedTurn))) {
    errors.push("временный сбой " + failure + " сменил дату или остался без объяснения");
  }
  latestFailure = "";
  deepBtn(panel, "Новый разговор").handlers.click();
  deepBtn(panel, "История витков").handlers.click();
  await settle();
  if (date.value !== "2" || !text(panel).includes("Последний виток закончил проверку")) {
    errors.push("после " + failure + " архив не перечитал ту же дату");
  }
}
if (errors.length) fail(errors.join("\n"));

// Ответ о сорванном витке приходит после выбора даты и после выбора ввода.
// В обоих случаях он больше не может запустить поиск следующего сегмента.
let releaseMissing;
for (const action of ["дата", "новый разговор"]) {
  sandbox.closeChatLive();
  delayedMissing = new Promise((resolve) => { releaseMissing = resolve; });
  const pending = reads.length;
  panel = sandbox.chatPanel("demo", st);
  if (!reads.slice(pending).some((url) => url.includes(missingTurn))) {
    fail("стенд не задержал чтение сорванного витка");
  }
  const before = reads.length;
  if (action === "дата") {
    const date = tag(panel, "SELECT");
    date.value = "0";
    date.handlers.change();
  } else {
    deepBtn(panel, "Новый разговор").handlers.click();
  }
  releaseMissing(missing);
  delayedMissing = null;
  await settle();
  if (reads.slice(before).some((url) => url.includes(emptyTurn))) {
    fail("запоздавший ответ продолжил поиск по архиву после переключения на " + action);
  }
  if (action === "дата" && !text(panel).includes("Прежний виток проверил первое решение")) {
    fail("запоздавший ответ заменил выбранную дату: " + text(panel));
  }
  if (action === "новый разговор" && panel.classList.contains("chat-archive-open")) {
    fail("запоздавший ответ закрыл вкладку нового разговора");
  }
}
say(panel, "новая реплика после чтения архива");
await settle();
got = sent(from);
if (got.length !== 1 || got[0].path !== "/api/projects/demo/chats" ||
    got[0].body.id !== "XR-100" || got[0].body.text !== "новая реплика после чтения архива") {
  fail("после архива реплика должна поднять новый чат цели: " + JSON.stringify(got));
}
console.log("DK-1214: история двух завершённых витков, новая реплика открыла отдельный чат цели");
// regcheck:test-end

console.log("poc_goalchat: ok");
