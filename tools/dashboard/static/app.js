// Экраны доски и задачи плюс панель разговора справа: список проектов, живые
// работы, секции со строками, запуск и стоп, журнал витка и лента разговора.
// Клиент только рисует готовый JSON и шлёт команды (решение
// LLD DK-112); все тексты вставляются через textContent, HTML из данных не
// собирается. Стоп называется стопом: возобновление это новый запуск,
// читающий состояние с диска.

// Порядок секций на экране, а не с доски: сервер отдаёт их своим порядком, а
// раскладывает список этот перечень. Blocked стоит выше Backlog нарочно.
// Припаркованная задача ждёт человека, и под очередью в сотню строк её никто
// не видел: «Blocked стоит после Backlog, а задачи там требуют внимания»
// (замечание пользователя).
const SECTION_ORDER = ["in-progress", "check", "blocked", "backlog"];

function el(tag, cls, text) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text !== undefined) node.textContent = text;
  return node;
}

// Частичная перерисовка (DK-316). Экран перечитывается по фокусу окна и по
// приходу события, и собранный заново список уводит из-под пальца всё сразу:
// место, на котором стоял человек, кнопку под фокусом, раскрытую запись
// черновика. Слой обновляет только изменившиеся узлы: у узла есть ключ (кто
// это) и отпечаток (из чего он нарисован). Совпал отпечаток, значит рисовать
// нечего, разошёлся, значит меняется один этот узел, а соседи остаются как
// стояли.

// Ключ и отпечаток живут на самом узле: между обновлениями клиентская часть
// не хранит состояние, а перерисовка приходит к уже нарисованному дереву и
// читает их оттуда.
function keyed(node, key, sign) {
  node.dataset.pkey = key;
  node.dataset.psign = sign === undefined ? "" : String(sign);
  return node;
}

// Дети коробки по описаниям вида {key, sign, make, fill}: make рисует узел с
// нуля, fill правит нарисованный по месту. Без fill изменившийся узел
// рисуется заново, но встаёт туда же, где стоял, и соседей это не задевает;
// fill нужен там, где узел держит живое: открытый поток событий, набранный
// текст, раскрытую запись.
function sync(box, items) {
  const was = new Map();
  for (const kid of Array.from(box.children)) {
    const key = kid.dataset && kid.dataset.pkey;
    if (key) was.set(key, kid);
  }
  const want = [];
  for (const item of items) {
    const sign = item.sign === undefined ? "" : String(item.sign);
    let node = was.get(item.key);
    if (!node) {
      node = item.make();
    } else if ((node.dataset.psign || "") !== sign) {
      if (item.fill) item.fill(node);
      else node = item.make();
    }
    want.push(keyed(node, item.key, sign));
  }
  // Порядок правится по месту: узел, стоящий там, где надо, не трогается
  // вовсе. Опустевшая коробка сбрасывает прокрутку, поэтому лишнее снимается
  // по одному, а не общим replaceChildren.
  let at = 0;
  for (const node of want) {
    if (box.children[at] !== node) box.insertBefore(node, box.children[at] || null);
    at += 1;
  }
  while (box.children.length > want.length) {
    box.removeChild(box.children[box.children.length - 1]);
  }
  return want;
}

// Узел по ключу где угодно в поддереве: перерисовка могла заменить сам узел, и
// найти его снова можно только по ключу, а не по прежней ссылке.
function findKey(root, key) {
  for (const kid of (root && root.children) || []) {
    if (kid.dataset && kid.dataset.pkey === key) return kid;
    const hit = findKey(kid, key);
    if (hit) return hit;
  }
  return null;
}

// Где стоял фокус: ключ ближайшего узла списка и номера детей от него вниз.
// Дорогой, а не ссылкой, потому что узел под фокусом перерисовка могла
// заменить, а место его в списке осталось прежним. Фокус вне списков (поле
// шапки, боковая колонка) слой не трогает: там ничего и не перерисовывается.
function focusSnap() {
  const node = document.activeElement;
  if (!node || !node.parentElement) return null;
  const path = [];
  let cur = node;
  while (cur.parentElement && !(cur.dataset && cur.dataset.pkey)) {
    path.unshift(Array.prototype.indexOf.call(cur.parentElement.children, cur));
    cur = cur.parentElement;
  }
  const key = cur.dataset && cur.dataset.pkey;
  if (!key) return null;
  const snap = { node, key, path };
  // Каретка в поле ввода это часть места: вернуть фокус в набранный текст и
  // поставить курсор в начало значит потерять то же самое.
  if (typeof node.selectionStart === "number") {
    snap.from = node.selectionStart;
    snap.to = node.selectionEnd;
  }
  return snap;
}

function focusBack(snap) {
  if (!snap) return;
  // Узел пережил обновление: трогать фокус незачем, лишний focus() ещё и
  // дёрнул бы экран к нему.
  if (document.activeElement === snap.node) return;
  let node = findKey(document.getElementById("groups"), snap.key);
  for (const at of snap.path) node = node && node.children[at];
  if (!node || !node.focus) return;
  node.focus();
  if (snap.from !== undefined && typeof node.setSelectionRange === "function") {
    node.setSelectionRange(snap.from, snap.to);
  }
}

// Якорь прокрутки: узел, по которому после перерисовки видно, сдвинулась ли
// картинка. Берётся тот, на котором стоял фокус, иначе первый видимый узел
// списка: на него человек и смотрит.
function anchorKey(groups, focus) {
  if (!groups) return "";
  if (focus && findKey(groups, focus.key)) return focus.key;
  const top = groups.getBoundingClientRect().top;
  for (const kid of groups.children) {
    if (!(kid.dataset && kid.dataset.pkey)) continue;
    if (kid.getBoundingClientRect().bottom > top) return kid.dataset.pkey;
  }
  return "";
}

// Место на экране целиком: прокрутка списка, фокус и якорь. Список прокручен
// внутри себя (.groups), а не окном, поэтому мерится он, а не страница.
// Сколько раз человек листал список. Обновление идёт через сеть, и пока ответ
// летит, палец успевает увести список: вернуть тогда прежнее место значит
// дёрнуть экран из-под пальца, и читать список на ходу становится нельзя
// (замечание пользователя). Считается тут именно человеческое листание:
// перерисовка свою прокрутку двигает синхронно, а событие о ней браузер шлёт
// позже, когда возвращать уже нечего.
let scrollSeen = 0;

// Слушатель ставится один раз на узел списка: узел живёт всю страницу, а
// экраны в нём сменяются.
function wireScrollWatch() {
  const groups = document.getElementById("groups");
  if (!groups || groups.dataset.scrollwired) return;
  groups.dataset.scrollwired = "1";
  groups.addEventListener("scroll", () => { scrollSeen += 1; });
}

function viewSnap() {
  const groups = document.getElementById("groups");
  wireScrollWatch();
  const focus = focusSnap();
  const key = anchorKey(groups, focus);
  const at = key ? findKey(groups, key) : null;
  return {
    groups,
    top: groups ? groups.scrollTop : 0,
    seen: scrollSeen,
    focus,
    key,
    at: at ? at.getBoundingClientRect().top : 0,
  };
}

function viewBack(snap) {
  if (!snap || !snap.groups) return;
  const groups = snap.groups;
  // Человек листал, пока летел ответ: место у списка теперь его, а не наше.
  // Возврат снимка тут и есть тот рывок, на который жалуются («экран
  // дёргается в момент обновления»).
  if (snap.seen !== undefined && scrollSeen !== snap.seen) {
    focusBack(snap.focus);
    return;
  }
  // Прокрутку возвращать приходится тем экранам, которые собираются целиком:
  // опустевший список сбрасывает её в ноль. Перерисованный по месту её и не
  // терял, и присваивание тут ничего не меняет.
  if (groups.scrollTop !== snap.top) groups.scrollTop = snap.top;
  focusBack(snap.focus);
  // Сдвиг раскладки над списком: полоса живых работ прибавляет карточку с
  // поднятой работой, и список едет вниз на её высоту. У верха списка сдвигать
  // нечего, там картинка и так стоит на месте.
  if (!snap.key || !snap.top) return;
  const node = findKey(groups, snap.key);
  if (!node) return;
  const dy = node.getBoundingClientRect().top - snap.at;
  if (dy) groups.scrollTop = snap.top + dy;
}

async function api(path, opts) {
  const init = {};
  if (opts && opts.method) init.method = opts.method;
  if (opts && opts.body !== undefined) {
    init.headers = { "Content-Type": "application/json" };
    init.body = JSON.stringify(opts.body);
  }
  const resp = await fetch(path, init);
  if (resp.status === 401) {
    location.href = "/login";
    throw new Error("нужен вход");
  }
  return { ok: resp.ok, status: resp.status, body: await apiBody(resp) };
}

// Скрытая вкладка ничего не спрашивает (DK-986). Периодических опросов у
// дашборда десяток, и вкладка, забытая открытой на переносной машине, гоняла
// их все: сервер отвечал в пустоту, а батарея садилась. Выключатель тут один
// на всех, потому что каждый опрос со своим условием разъезжался бы уже на
// втором, а забытый заводился бы снова с любого экрана.
//
// Данные после возврата догоняются, и первым рядом идёт то, на что человек
// смотрит сразу: доска, полка ждущих и занятость открытого разговора. Иначе он
// видел бы состояние той минуты, когда уходил, и читал его как настоящее.
// Остальные опросы встают следом лесенкой, по ступеньке в WAKE_STEP, и весь
// догон укладывается в секунду с небольшим. Разом их будить незачем: десять
// запросов в один кадр это всплеск и на сервере, и на возвращённой вкладке
// (замечание ревью).
const polls = new Set();

// Ступенька лесенки и её потолок. Потолок держит догон в пределах секунды с
// небольшим, когда опросов на экране больше семи: дальние ступеньки садятся на
// него и идут кучнее, но одним кадром догон всё равно не приходит.
const WAKE_STEP = 150;
const WAKE_SPAN = 1200;

// Заведённые ступеньки лесенки. Человек возвращается на вкладку и тут же
// уходит снова, а недобуженная ступенька всё равно долетала до запроса уже на
// скрытой вкладке: отложенный вызов о втором уходе не знал (замечание ревью).
// Сами ступеньки снимаются здесь, а видимость проверяет ещё и разбуженный
// круг перед запросом: отложенный вызов успевает прийти между двумя строками.
let wakeStairs = [];

const stairsDrop = () => {
  for (const id of wakeStairs) clearTimeout(id);
  wakeStairs = [];
};

const hiddenTab = () => document.visibilityState === "hidden";

// Опрос по кругу: run зовётся раз в ms, пока вкладка на виду. Возврат к
// вкладке идёт за очередной круг. Снимается возвращённой функцией, её экраны
// кладут в свои перечни живого (agentLive, chatLive) наравне с потоками.
// Признак eager ставят опросы первого ряда: их догон идёт без ступеньки.
function pollEvery(ms, run, eager) {
  const poll = { timer: null, dead: false, eager: Boolean(eager) };
  const arm = () => {
    if (poll.dead || poll.timer !== null || hiddenTab()) return;
    poll.timer = setTimeout(() => { step().catch(console.error); }, ms);
  };
  const step = async () => {
    poll.timer = null;
    // Скрытая вкладка запроса не шлёт, чей бы вызов сюда ни пришёл: свой
    // круг, ступенька лесенки или пробуждение. Круг не заводится заново,
    // поднимет его возврат к вкладке.
    if (poll.dead || hiddenTab()) return;
    try {
      await run();
    } catch (err) {
      console.error(err);
    }
    arm();
  };
  poll.wake = () => {
    if (poll.timer !== null) clearTimeout(poll.timer);
    poll.timer = null;
    step().catch(console.error);
  };
  // Уход в фон снимает и заведённый круг. Без этого вкладка успевала спросить
  // сервер по разу на каждый опрос уже после того, как человек её спрятал:
  // срок круга выходил в фоне, и замер числа запросов это видел.
  poll.sleep = () => {
    if (poll.timer !== null) clearTimeout(poll.timer);
    poll.timer = null;
  };
  polls.add(poll);
  arm();
  return () => {
    poll.dead = true;
    if (poll.timer !== null) clearTimeout(poll.timer);
    poll.timer = null;
    polls.delete(poll);
  };
}

// Одна отложенная ходка тем же правилом. Ею живут опросы, которые заводят
// следующий круг сами из своего обработчика: у них круг идёт от конца ответа,
// а не от начала запроса, и медленный сервер не получает очередь заходов.
function pollOnce(ms, run, eager) {
  const poll = { timer: null, dead: false, eager: Boolean(eager) };
  const fire = () => {
    poll.timer = null;
    if (poll.dead) return;
    // Вкладка снова в фоне: ходка остаётся неотработанной и ждёт возврата.
    // Из набора опрос при этом не уходит, иначе будить было бы некого.
    if (hiddenTab()) return;
    poll.dead = true;
    polls.delete(poll);
    run();
  };
  poll.wake = () => {
    if (poll.timer !== null) clearTimeout(poll.timer);
    fire();
  };
  poll.sleep = () => {
    if (poll.timer !== null) clearTimeout(poll.timer);
    poll.timer = null;
  };
  polls.add(poll);
  if (!hiddenTab()) poll.timer = setTimeout(fire, ms);
  return () => {
    poll.dead = true;
    if (poll.timer !== null) clearTimeout(poll.timer);
    poll.timer = null;
    polls.delete(poll);
  };
}

// Каденция опроса по ключу стенда. Человеку остаются умолчания из кода, а
// браузерному тесту нужен свой темп: он кладёт число миллисекунд в localStorage
// до старта страницы, и каждый круг опроса приходит быстрее. Записано нечислом
// или короче десятой доли секунды, и стоит умолчание, поэтому случайная запись
// в хранилище темп человеку не меняет.
const pollRate = (key, def) => {
  const raw = Number(localStorage.getItem("devkit.poll." + key));
  return raw >= 100 ? raw : def;
};

document.addEventListener("visibilitychange", () => {
  // Недобуженные ступеньки снимаются в обе стороны. Уход в фон гасит их
  // вместе с кругами, а возврат заводит лесенку заново, и ступеньки прошлого
  // возврата пришлись бы поверх новых.
  stairsDrop();
  if (hiddenTab()) {
    for (const poll of [...polls]) poll.sleep();
    return;
  }
  let step = 0;
  for (const poll of [...polls]) {
    if (poll.eager) {
      poll.wake();
      continue;
    }
    step += 1;
    wakeStairs.push(setTimeout(() => { poll.wake(); },
      Math.min(step * WAKE_STEP, WAKE_SPAN)));
  }
});

// Ответ бывает и не от дашборда: до него стоит внешний вход, и свой отказ
// (413 на длинное тело, 502 на упавший бэкенд) он пишет страницей html.
// Разбор такой страницы падал SyntaxError, и человек читал жалобу движка js
// вместо причины (жалоба пользователя на снимок через внешний вход). Тут
// нечитаемое тело сводится к тем же полям, что у ответа дашборда: код и слова.
async function apiBody(resp) {
  const text = await resp.text();
  try {
    return JSON.parse(text);
  } catch (e) {
    return { error: outerFail(resp.status, resp.statusText, text) };
  }
}

// Слова про отказ внешнего входа: известные коды названы по-человечески, у
// остальных берётся код со статусом, а хвост страницы отбрасывается, в нём
// разметка.
//
// У 502 и 504 сказан один факт: связи с дашбордом на машине человека нет.
// Догадок о причинах тут нет нарочно, ни строкой, ни подсказкой: уснувший
// ноутбук, моргнувшая сеть и перезапуск дашборда человеку не помогали и
// читались лишними словами (замечание пользователя). Коды разведены одним
// словом: 502 это связи нет вовсе, 504 это истёк срок ожидания.
//
// Хвоста про судьбу набранного тут нет: он не влезал в строку рядом с самим
// отказом, а неушедшая реплика и так видна в ленте своим пузырём с кнопкой
// повтора, набранное же остаётся в форме и без обещаний.
function outerFail(status, statusText, text) {
  const who = "внешний вход";
  if (status === 413) {
    return "снимок слишком большой для внешнего входа (413): " +
      "уменьшите картинку или отправьте её меньшим куском";
  }
  const gone = "не удалось установить связь с дашбордом на вашем компьютере";
  if (status === 502) {
    return gone + " (502).";
  }
  if (status === 504) {
    return gone + ", истёк срок ожидания (504).";
  }
  const said = String(text || "").replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();
  return who + " ответил " + status + (statusText ? " " + statusText : "") +
    (said ? ": " + truncate(said, 120) : "");
}

// Всплывающие контейнеры экрана (список кольца, выбор подписки, меню плюса,
// выпадающий список чатов) закрываются одинаково и тремя путями: повторным
// нажатием по своей кнопке, кликом мимо и Escape. Прежде каждый заводил свою
// закрывалку, у кольца её не было вовсе, и открытый список висел до ухода с
// экрана (жалоба пользователя). Учёт общий нарочно: правило «мимо закрывает»
// разъезжается ровно тогда, когда его пишут по разу на всплывашку.
const popupsOpen = new Set();

// popupHold ставит открытую всплывашку на учёт: node это её контейнер, клик
// внутри него закрытия не значит, shut прячет её саму.
function popupHold(node, shut) {
  const held = { node, shut };
  popupsOpen.add(held);
  return held;
}

// popupDrop снимает всплывашку с учёта, не закрывая: так уходит та, которую
// закрыли своей же кнопкой.
function popupDrop(held) {
  if (held) popupsOpen.delete(held);
}

// nodeInside отвечает, лежит ли узел внутри контейнера. Обход идёт по
// родителям, а не через node.contains: в дереве стенда contains это проверка
// класса, и всплывашка закрывалась бы от клика по себе самой.
function nodeInside(box, node) {
  for (let at = node; at; at = at.parentNode) {
    if (at === box) return true;
  }
  return false;
}

// popupsShut закрывает открытые всплывашки, кроме той, внутри которой стоит
// названный узел. Без узла закрываются все: так уходит список, когда рядом
// открывают соседний.
function popupsShut(target) {
  for (const held of [...popupsOpen]) {
    if (target && nodeInside(held.node, target)) continue;
    popupsOpen.delete(held);
    held.shut();
  }
}

document.addEventListener("click", (ev) => {
  if (!popupsOpen.size) return;
  popupsShut(ev.target);
});

document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !popupsOpen.size) return;
  // Escape гасит только всплывашки: панель разговора и формы держат свои
  // ответы на ту же клавишу, и отбирать её у них нечем.
  if (ev.stopPropagation) ev.stopPropagation();
  popupsShut(null);
});

// Хэш это экран: пустой хэш главная (список проектов), "#проект" доска,
// "#проект/DK-NNN" задача, "#проект/draft/DK-NNN" запись накопителя с
// грумингом и его исходом, "#проект/sess" сессии проекта, "#проект/feed" лента
// уведомлений. Прежний адрес раздела «Агенты» ("#/agents" с запросом хвостом)
// никуда не ведёт сам по себе: он переезжает на таб сессий текущего проекта
// вместе с набранным запросом.
//
// Панель разговора это хвост адреса, а не свой экран (LLD DK-430, решение 5):
// "#проект/chat/<адрес>" открывает её над доской, "#проект/DK-NNN/chat/<адрес>"
// над экраном задачи. Хвост отрезается первым, остальное читается как раньше,
// поэтому панель встаёт над любым экраном проекта и своего состояния не
// заводит. Адрес разговора это либо id сессии, либо ID задачи, и второе значит
// «последний разговор этой задачи».
//
// Старые адреса ведут в ту же панель и продолжают работать ссылками:
// "#проект/agent/DK-NNN" это экран задачи с открытой панелью её разговора,
// "#проект/session/<id>" доска с панелью этой сессии, а "#проект/chat/DK-NNN"
// ложится в новую форму как есть.
function route() {
  const h = decodeURIComponent(location.hash.replace(/^#/, ""));
  const cutChat = h.indexOf("/chat/");
  if (cutChat >= 0) {
    const rt = routeScreen(h.slice(0, cutChat));
    rt.chat = h.slice(cutChat + "/chat/".length);
    return rt;
  }
  const old = h.match(/^([^/]+)\/(agent|session)\/(.+)$/);
  if (old) {
    const rt = routeScreen(old[1] + (old[2] === "agent" ? "/" + old[3] : ""));
    rt.chat = old[3];
    return rt;
  }
  return routeScreen(h);
}

function routeScreen(h) {
  const parts = h.split("/");
  if (!h) return { proj: "", id: "", home: true };
  // Запрос раздела живёт в адресе, как у выдачи поиска задач: набранное
  // переживает обновление экрана и кнопку «назад».
  if (h === "/agents" || parts[0] === "" && parts[1] === "agents") {
    return { proj: "", id: "", agents: true, q: parts.slice(2).join("/") };
  }
  if (parts.length >= 2 && parts[1] === "feed") {
    return { proj: parts[0], id: "", feed: true };
  }
  // Заведение спрашивает, что заводят, и только потом открывает свою форму:
  // одна форма на оба случая мешала поля черновика с полями строки доски
  // (замечание пользователя про кашу полей). Вид стоит в адресе, поэтому на
  // форму можно сослаться и вернуться в неё кнопкой «назад».
  if (parts.length >= 2 && parts[1] === "new") {
    return { proj: parts[0], id: "", make: true, kind: parts[2] || "" };
  }
  if (parts.length >= 2 && parts[1] === "drafts") {
    return { proj: parts[0], id: parts[2] || "", drafts: true };
  }
  // Сессии проекта это третий таб доски: свой адрес нужен ему по той же
  // причине, что и накопителю, чтобы таб переживал обновление и кнопку
  // «назад», а набранный запрос жил в адресе.
  if (parts.length >= 2 && parts[1] === "sess") {
    return { proj: parts[0], id: "", sess: true, q: parts.slice(2).join("/") };
  }
  // Запрос стоит в адресе (LLD DK-328): выдача становится ссылкой и переживает
  // кнопку «назад». Хвост собирается обратно, потому что косая черта в самом
  // запросе разрезала бы его на части.
  if (parts.length >= 2 && parts[1] === "find") {
    return { proj: parts[0], id: "", find: true, q: parts.slice(2).join("/") };
  }
  if (parts.length >= 3 && parts[1] === "draft") {
    // Экран подготовленной задачи это хвост адреса записи: ссылка на задачу
    // из чата ведёт внутрь её записи (DK-1564, решение 4), а крошки адреса
    // возвращают на саму запись.
    if (parts.length >= 5 && parts[3] === "prepared") {
      return { proj: parts[0], id: parts[2], draft: true, prepared: parts.slice(4).join("/") };
    }
    return { proj: parts[0], id: parts[2], draft: true };
  }
  // Путь документа относителен docs/, как в колонке «Ссылка» доски: хвост
  // склеивается обратно, потому что косые черты в нём свои.
  if (parts.length >= 3 && parts[1] === "doc") {
    return { proj: parts[0], id: "", doc: true, path: parts.slice(2).join("/") };
  }
  // Раздел LLD; запрос поиска живёт в адресе, как у выдачи поиска задач.
  if (parts.length >= 2 && parts[1] === "lld") {
    return { proj: parts[0], id: "", lldList: true, q: parts.slice(2).join("/") };
  }
  const cut = h.indexOf("/");
  if (cut < 0) return { proj: h, id: "" };
  return { proj: h.slice(0, cut), id: h.slice(cut + 1) };
}

// Выбранный проект переживает уход на главную. Хэш главной пуст, и без памяти
// раздел «Доска» вёл оттуда на первый проект списка, а не на тот, с которого
// человек ушёл: выбор приходилось делать заново после каждого захода на
// главную (замечание пользователя).
const LAST_PROJECT_KEY = "devkit.dash.project";

function lastProject() {
  try {
    return localStorage.getItem(LAST_PROJECT_KEY) || "";
  } catch (e) {
    return "";
  }
}

function keepProject(name) {
  if (!name) return;
  try {
    localStorage.setItem(LAST_PROJECT_KEY, name);
  } catch (e) {
    // Приватный режим браузера запрещает запись: память выбора это удобство, и
    // ронять из-за неё экран незачем.
  }
}

function currentProject(projects) {
  const want = route().proj;
  // Проект из хэша запоминается: он и есть выбор человека, а не догадка экрана.
  if (want) {
    const named = projects.find((p) => p.name === want);
    if (named) keepProject(named.name);
    if (named) return named;
  }
  const kept = projects.find((p) => p.name === lastProject());
  return kept || projects[0] || null;
}

// Состояние проекта одним кружком (макет «00 Главная»): серый работы нет,
// зелёный идёт работа, красный требуется внимание. Внимание берётся с доски, а
// не из ленты: лента говорит о случившемся, а кружок о том, что ждёт сейчас, и
// задача в Check ждёт ровно человека. Цветом одним такое не сказать, поэтому
// рядом с зелёным и красным стоит причина словами, а у серого её нет: сказать
// о нём нечего.
function projectState(p) {
  const works = (p.works || []).length;
  if (works) {
    return { cls: "pd-run pulse", short: works + " в работе" };
  }
  const check = (p.sections && p.sections.check) || 0;
  if (check) return { cls: "pd-warn", short: "ждёт проверки" };
  return { cls: "", short: "" };
}

function renderSidebar(projects, current) {
  const nav = document.getElementById("projects");
  const sel = document.getElementById("pselect");
  // Колонка живёт на том же слое, что доска и лента: обновление по фокусу окна
  // перебирало её целиком, и открытая выпадашка шапки схлопывалась под рукой
  // вместе с колонкой (DK-411). Отпечаток строки это её вид: имя, подсветка
  // выбранного проекта, кружок состояния и число рядом.
  const here = current ? current.name : "";
  sync(nav, projects.map((p) => {
    const st = projectState(p);
    return {
      key: p.name,
      sign: [p.name === here ? "on" : "", st.cls || "", st.short || ""].join("|"),
      make: () => {
        const item = el("div", "sitem" + (p.name === here ? " on" : ""));
        item.append(el("span", "pdot" + (st.cls ? " " + st.cls : "")));
        item.append(document.createTextNode(p.name));
        item.append(el("span", "n", st.short));
        item.addEventListener("click", () => { goKeepingChat(p.name); });
        return item;
      },
    };
  }));
  sync(sel, projects.map((p) => ({
    key: p.name,
    sign: p.name === here ? "on" : "",
    make: () => {
      const opt = el("option", "", p.name);
      opt.value = p.name;
      opt.selected = p.name === here;
      return opt;
    },
  })));
  sel.onchange = () => { goKeepingChat(sel.value); };
  // Счётчика работ в колонке больше нет: сессии переехали в таб доски, и число
  // стоит на самом табе, рядом с тем списком, который оно считает.
}

// Ответ на нажатие всплывает карточкой поверх экрана, а не строкой над
// списком. Строкой он стоял в потоке документа, и появление слов о нажатии
// («конвейер задачи DK-136 поднят в tmux-сессии task-DK-136») двигало доску
// вниз на свою высоту: человек жал кнопку, а экран уезжал из-под пальца
// (приёмка DK-316). Карточка лежит в том же фиксированном углу, что и события
// ленты, и не трогает раскладку ни появлением, ни уходом.
//
// Ответ на экране один: слова о начале («запуск DK-136...») сменяются словами
// об исходе, а не копятся столбиком. Удача гаснет сама, отказ ждёт крестика:
// причину отказа человек читает, а не ловит.
const RESULT_LIFE = 6000;
let resultToast = null;

function sayResult(text, isError) {
  if (resultToast) resultToast.dismiss();
  resultToast = null;
  if (!text) return;
  const body = el("div", "ft");
  body.append(el("b", "", text));
  resultToast = toast({
    parts: [body],
    body,
    life: isError ? 0 : RESULT_LIFE,
    cls: isError ? "res err" : "res",
  });
}

// Переход на экран поднятой работы после удачного запуска (DK-286): обычный
// уход с экрана снимает сказанное (хэш-обработчик ниже стирает прежний
// ответ), а тут снимать нечего. Человек только что нажал кнопку и ждёт ровно
// этих слов. Флаг одноразовый: следующий хэш-переход, чей бы он ни был, снова
// стирает карточку, как и раньше.
let keepResult = false;

async function goKeepingResult(hash) {
  keepResult = true;
  goKeepingChat(hash);
  await refresh();
}

// Догон записи после старта (DK-1254): ручка запуска отвечает, как только
// поднялась сессия, а статус и этап пишет уже сама сессия командой
// `taskctl move`, и между ответом и записью проходят секунды. Обход
// goKeepingResult читает доску заведомо раньше этой записи, и форма
// оставалась без шапки «сейчас» и степпера этапов до случайного повода
// (фокус окна, возврат на вкладку). Постоянного опроса на форме нет нарочно,
// ради батареи телефона, и догон поэтому не круг, а несколько обходов с
// паузой. Успех виден тем же способом, что и всякая другая перерисовка формы:
// следующий refresh приходит с другим отпечатком экрана, и renderTask сам
// гасит догон вместе с прочими живыми потоками формы (closeAgentLive).
// Недогнавший счётчик гасит себя сам, потолком попыток.
const RUN_CATCHUP_MS = 1500;
const RUN_CATCHUP_TRIES = 5;
function runCatchup() {
  let left = RUN_CATCHUP_TRIES;
  let dead = false;
  let poll = null;
  agentLive.push(() => {
    dead = true;
    if (poll) poll();
    poll = null;
  });
  const step = async () => {
    left -= 1;
    poll = null;
    try {
      await refresh();
    } catch (err) {
      console.error(err);
    }
    // Экран мог уйти прямо во время этого refresh: догнавшая запись меняет
    // отпечаток, и renderTask уже погасил догон вместе с прежними живыми
    // потоками формы. Заводить следующий круг поверх погашенного нельзя,
    // иначе опрос повиснет без места в agentLive и не снимется уходом с формы.
    if (dead || left <= 0) return;
    poll = pollOnce(RUN_CATCHUP_MS, step, true);
  };
  poll = pollOnce(RUN_CATCHUP_MS, step, true);
}

// Запуск и стоп. Ответ сервера показывается словами: и удача, и причина
// отказа (занятый замок, пропавший tmux или goal-run) видны с экрана.
// Подписка едет полем harness. Если оно пустое, сервер берёт подписку
// из вердикта agentctl pick или умолчание машины.
// При запуске afterOk задаёт экран работы. Пустой хэш оставляет текущий
// экран. Прямое закрытие обновляет текущий экран при любом хэше.
async function startRun(project, id, harness, afterOk, tier, effort, intent) {
  sayResult("запуск " + id + (harness ? " на подписке " + harness : "") + "...");
  const body = { id };
  if (intent) body.intent = intent;
  if (harness) body.harness = harness;
  // Ярус едет только выбранный рукой: пустое поле это «как назначено», и ярус
  // тогда называет вердикт agentctl pick на стороне сервера.
  if (tier) body.tier = tier;
  // Глубина размышления едет тем же правилом: пустое поле это вердикт, а
  // выбранный рукой уровень перебивает и его, и строку «Эффорт:» файла задачи.
  if (effort) body.effort = effort;
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/runs",
    { method: "POST", body });
  const said = apiSaid(r);
  if (r.ok && afterOk && r.body.kind !== "close") {
    await goKeepingResult(afterOk);
    // Догон встаёт только на экране этой самой работы: он читает форму
    // задачи, и заводить его ради строки списка (afterOk пуст) незачем.
    runCatchup();
    // Панель запуск не трогает вовсе: он оставляет след памятью подъёма, а
    // кнопка чата задачи по ней моргает рамкой.
    markRunLive(project, id, r.body.session || "");
    sayResult(said, false);
    return;
  }
  sayResult(said, !r.ok);
  if (r.ok) await refresh();
}

// При потере ответа сначала читаем квитанцию. Отсутствие записи позволяет
// повторить тот же запрос с тем же ключом, даже если первый ещё в дороге.
async function chatRunWithReceipt(project, body, readFirst, retryMissing = true) {
  const path = "/api/projects/" + encodeURIComponent(project) + "/runs";
  const request = value => api(path, { method: "POST", body: value }).catch(() => null);
  // Внешний вход может вернуть 502 или 504 уже после запуска дашбордом.
  const lost = result => !result || (result.status >= 500 && !result.body?.unknown && !result.body?.run_receipt);
  let result = readFirst ? null : await request(body);
  if (!lost(result)) {
    return result;
  }
  result = await request({ ...body, receipt_only: true });
  if (retryMissing && result?.status === 404 && result.body.missing) result = await request(body);
  if (!lost(result)) {
    return result;
  }
  return { ok: false, body: { unknown: true, error: "результат запуска не подтвердился" } };
}

// Стоп строки. Сессию называют, когда по строке работает не одна: сервер тогда
// отвечает списком, а выбор остаётся за человеком (DK-716). Ответ возвращается
// целиком: строку таба сессий снимает с экрана тот, кто звал, и делать это по
// неудавшейся ручке нельзя, а список для выбора читает кнопка стопа.
async function stopRun(project, id, session) {
  sayResult("стоп " + id + "...");
  const tail = session ? "?session=" + encodeURIComponent(session) : "";
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/runs/"
    + encodeURIComponent(id) + tail, { method: "DELETE" });
  // Список сессий это не отказ, а вопрос: слова про него говорит сама кнопка
  // рядом с выбором, и красная строка результата тут сбивала бы с толку.
  const asks = !r.ok && r.body && Array.isArray(r.body.sessions) && r.body.sessions.length > 1;
  if (!asks) sayResult(r.body.message || r.body.error || "", !r.ok);
  if (r.ok) await refresh();
  return r;
}

// Полоски «работает N агентов» над доской больше нет вовсе. Она пережила два
// переезда и обессмыслилась на втором: сессии стоят своим табом с числом на
// нём, а строка над доской повторяла это число и уводила туда же вторым
// способом (решение пользователя).


// Живой разговор о строке: в чате задачи прямо сейчас идёт ход, а работы за
// строкой доска не видит (поле talk_state, tasks.go). Это третье состояние
// строки, не работа и не пустота. Работой разговор не становится нарочно.
// Строку присваивает запись реестра, и чат, открытый ради вопроса, кнопку
// запуска у неё не отбирает (развилка 1, защита DK-460). Молчать о разговоре
// тоже нельзя. Человек попросил агента в чате продолжить работу, агент
// работал, а строка стояла такой же, какой была до просьбы. Слово человека про
// итог, «мутно как-то» (третья приёмка).
function rowTalkLive(row) {
  return (row && row.talk_state) || "";
}

// Что говорит признак разговора. Первая фраза про то, что происходит, вторая
// про то, чего это не значит. Без второй человек читает живой разговор как
// взятую работу и ждёт от строки «Стопа».
function talkTip(row) {
  const st = rowTalkLive(row);
  if (!st) return "";
  const what = st === WORK_WAIT ? "агент разговора ждёт ответа человека"
    : "по задаче идёт ход в разговоре";
  return "Разговор: " + what + ". Работой строки это не считается: "
    + "работу заявляет команда доски, а не реплика в чате.";
}

// Приписка к подсказке запуска у строки с живым разговором. Кнопка остаётся на
// месте и поднимает исполнителя по вердикту pick, как поднимала. Работы за
// разговором никто не заявлял. Сказать об этом надо до нажатия, иначе человек
// заводит второго агента рядом с говорящим и узнаёт об этом после.
function talkWarn(row) {
  if (!rowTalkLive(row)) return "";
  return "По задаче идёт разговор, и запуск поднимет исполнителя рядом с ним: "
    + "продолжают разговор из него самого, кнопкой чата.";
}

// Чип живого разговора на форме задачи. В списке о том же говорит кружок у
// номера, а на форме кружка нет вовсе, и без чипа форма о разговоре молчала бы.
//
// Ждущий разговор рядом с чипом ожидания не встаёт. Оба сказали бы одно и то
// же разными словами, а чип ожидания знает больше: источник вопроса и срок.
function talkChip(row) {
  const st = rowTalkLive(row);
  if (!st) return null;
  if (st === WORK_WAIT && row.waiting && row.waiting.state) return null;
  const word = st === WORK_WAIT ? "разговор ждёт ответа" : "разговор идёт";
  return withTip(el("span", "chip c-talk", word), talkTip(row));
}

// Кружок состояния перед номером строки: одна точка на все случаи вместо
// россыпи чипов. Зелёная это живая работа, жёлтая ожидание человека, серая
// работа не наша (чужая сессия) или ожидание снаружи. Строка, за которой
// никто не стоит, кружка не носит вовсе: пустая точка на каждой строке доски
// ела бы место и ничего не говорила. Слова состояния приходят подсказкой, а не
// текстом рядом: место в строке отдано заголовку задачи.
function rowDot(project, row) {
  const w = row.waiting;
  const live = row.run && row.run !== "gone";
  const own = row.run === "tmux" || row.run === "session";
  let kind = "";
  let tip = "";
  if (w && w.state) {
    // Ожидание человека читается раньше живости: пока агент ждёт ответа, ход
    // задачи стоит, и точка обязана звать человека, а не докладывать, что
    // сессия жива.
    kind = "sd-wait";
    const qs = w.questions || [];
    tip = w.state + ", источник: " + (w.note || "не назван") + "." +
      (qs.length ? " Вопрос: " + qs.join("; ") : "");
  } else if (live && own) {
    kind = "sd-run pulse";
    tip = "работает: живая сессия ведёт задачу";
  } else if (live) {
    kind = "sd-out";
    tip = "работа идёт снаружи: задачу ведёт чужая сессия";
  } else if (rowTalkLive(row)) {
    // Разговор о задаче идёт, а работы за строкой не заявлено. Точка тут
    // своего цвета, и пульс у неё стоит только под идущий ход.
    kind = "sd-talk" + (row.talk_state === WORK_BUSY ? " pulse" : "");
    tip = talkTip(row);
  } else if (STAGE_WAITS.includes(row.stage)) {
    // Ожидание красит точку оранжевым цветом ожиданий словаря: слово этапа
    // рядом называет работу, на которой задача встала, и сказать «стоит»
    // остаётся точке (DK-1119, ход 3 макета). Серая точка тут не отличалась
    // от строки, за которой не идёт ничего.
    kind = "sd-wait" + (row.stage === "ждёт человека" ? " you" : "");
    tip = "ждём: " + row.stage + ", живой сессии за этапом нет по смыслу";
  } else {
    return null;
  }
  const dot = withTip(el("span", "sdot " + kind), tip);
  dot.setAttribute("aria-label", tip);
  // С кружка идущей работы есть ход в разговор: со строки туда вёл чип
  // «работает», и вместе с ним дорога бы пропала. С точки разговора дорога та
  // же и нужнее. Посмотреть, чем занят агент, человек идёт именно туда.
  if (live || rowTalkLive(row)) {
    dot.classList.add("clicky");
    dot.addEventListener("click", (ev) => {
      ev.stopPropagation();
      location.hash = boardChatHash(project, row.talk_chat || row.id);
    });
  }
  return dot;
}

// Этапы ожидания: словарь этапов держит их этими словами (internal/stage,
// DK-911), старые «снаружи» и «уточнение» taskctl переводит в них сам.
const STAGE_WAITS = ["ждёт человека", "ждёт события", "ждёт очереди"];

// Состояние работы на форме задачи: те же слова и тот же вид чипа, что в табе
// сессий, потому что состояние одно на весь дашборд. Кто её ведёт (наша
// tmux-сессия, окно человека, поднятое мимо дашборда), стоит подсказкой: это
// про происхождение работы, а не про то, идёт ли она.
function liveChip(work) {
  if (!work) return null;
  const chip = workLiveChip(work, Date.now());
  if (!chip) return null;
  const who = work.via === "tmux" ? "сессия дашборда"
    : work.via === "session" ? "интерактивная сессия"
    : "сессии дашборда нет, работа поднята мимо него";
  return withTip(chip, who);
}

// Восемь этапов работы словаря (internal/stage.Kinds без ожиданий, DK-911) в
// том же порядке: лента строки списка и степпер формы идут по нему. Ожидания
// сюда не входят, у них в ленте своего деления нет, они подсвечивают деление
// этапа работы, на котором задача встала (row.stage_at, DK-1119).
const STAGE_ORDER = ["постановка", "разработка", "вычитка", "ревью", "доработка",
  "слияние", "выкат", "проверка"];

// Цвет словаря по этапу (макет DK-1119, лист «14 Этап задачи, ход 2»): группы
// делят цвет, а не назначают его на строку («разработка и доработка зелёные,
// ревью и вычитка жёлтые, слияние и выкат синие, проверка сиреневая», слова
// человека). «Постановка» в перечне цветов не названа: она идёт тем же
// зелёным, что и разработка, как черновой этап работы того же рода.
const STAGE_COLOR = {
  "постановка": "k-dev",
  "разработка": "k-dev",
  "доработка": "k-dev",
  "вычитка": "k-rev",
  "ревью": "k-rev",
  "слияние": "k-ship",
  "выкат": "k-ship",
  "проверка": "k-ver",
};

// Ожидание это не этап, а остановка на этапе: слово обязано называть работу
// («ожидание диспетчера это норма, а не этап; слово этапа должно называть
// работу», слово человека после приёмки первого хода). У записи ожидания
// taskctl отдаёт stage_at, этап работы, на котором задача встала, и слово
// берётся оттуда. Записи старого формата stage_at не несут (цель на витке), и
// им слово остаётся словом ожидания, пока это чинит DK-1193.
function stageWaiting(row) {
  return STAGE_WAITS.includes(row.stage);
}

// Закрыт ли этап: taskctl отдаёт под строкой и последний закрытый этап
// работы, когда открытого нет (DK-1205), и говорит об этом полем
// stage_state. Сессии за закрытым этапом не бывает, а вместо неё taskctl
// судит о голове задачи (stage_head): есть ли сессия, которая поднимет
// следующий этап.
function stageClosed(row) {
  return row.stage_state === "закрыт";
}

// Момент, от которого тикает возраст: у открытого этапа его начало, у
// закрытого конец. Оба приходят в unix-секундах.
function stageTickFrom(row) {
  return stageClosed(row) ? row.stage_end : row.stage_since;
}
function stageWord(row) {
  if (stageWaiting(row) && row.stage_at) return row.stage_at;
  return row.stage;
}

// Ждут ли человека: у строки в Check с приёмкой не за агентом решение за ним,
// и это то же ожидание, что этап «ждёт человека». Прежде о нём говорил чип
// «ждёт вашей приёмки», снятый вместе с чипом «агент проверит сам»: он
// дублировал слово «проверка», а метка «вы» при слове говорит то же короче
// (замечание 9 приёмки).
function stageYours(row) {
  if (row.stage === "ждёт человека") return true;
  return row.sect === "check" && row.accept && row.accept !== "agent";
}

// Класс цвета строки этапа: закрытый этап серый поверх любой группы, за ним
// никто не работает, и цвет группы обещал бы ход, которого нет; брошенная
// сессия красит в красный поверх группы этапа, ожидание человека оранжевым
// (цвет ожиданий словаря), машинное ожидание оставляет цвет того этапа
// работы, на котором задача встала, а у этапа работы с сессией цвет берёт
// словарь STAGE_COLOR.
function stageKindClass(row) {
  if (stageClosed(row)) return "k-done";
  if (row.stage_session === "сессии нет, брошена") return "k-gone";
  if (stageYours(row)) return "k-you";
  if (stageWaiting(row) && !row.stage_at) return "k-wait";
  return STAGE_COLOR[stageWord(row)] || "k-dev";
}

// Подсказка колонки хода: слово этапа, круг с возрастом, состояние сессии и
// причина остановки. Видимым текстом слова о сессии не стоят нигде (решение
// человека), а на ноутбуке в подсказку ушли ещё круг и возраст: в колонке они
// съедали слово до обрубка «ж...» (замечание 4 приёмки). Собирается подсказка
// из двух хвостов: через запятую идёт состояние сессии, через точку с запятой
// причина остановки.
function stageTail(row) {
  if (stageClosed(row)) return row.stage_head || "";
  return row.stage_session || "";
}
function stageNote(row) {
  const notes = [];
  if (stageWaiting(row)) {
    if (!row.stage_at) notes.push("запись без этапа работы (DK-1193)");
    else notes.push(row.stage + (row.block ? ": " + row.block : ""));
  }
  if (stageYours(row) && row.stage !== "ждёт человека") {
    notes.push("приёмка за вами" + (row.barrier ? ", барьер «" + row.barrier + "»" : ""));
  }
  for (const said of row.notes || []) {
    if (/^код слит/.test(said) || /^без выката/.test(said)) notes.push(said);
  }
  return notes.join("; ");
}
function stageTip(row, now) {
  const bits = [stageWord(row)];
  const age = stageAgeText(stageTickFrom(row), row.stage_round, now, stageClosed(row));
  if (age) bits.push(age);
  const tail = stageTail(row);
  if (tail) bits.push(tail);
  const note = stageNote(row);
  return bits.join(", ") + (note ? "; " + note : "");
}

// Пометки при слове этапа: песочные часы у машинного ожидания (диспетчер ждёт
// события или очереди, работа за задачей не идёт) и метка «вы» там, где ход
// стоит за человеком. Слово при этом остаётся словом работы, и по строке видно
// и то, какой этап, и то, что он встал.
// На форме те же пометки крупнее (классы youf и hgf), в строке мельче (you и
// hg): размер тут единственная разница, и знание о том, когда пометка нужна,
// лежит в одном месте.
function stageMarks(row, form) {
  const out = [];
  if (stageYours(row)) out.push(stageMark(row, form ? "youf" : "you", "вы"));
  else if (stageWaiting(row)) out.push(stageMark(row, form ? "hgf" : "hg", ""));
  return out;
}

// Пометка с подсказкой по нажатию. Родная подсказка браузера живёт наведением,
// а на телефоне наведения нет вовсе: пометка стояла там немой, и причина
// остановки не читалась ничем (замечание 3 приёмки второго круга). Приём тот
// же, что у слагаемых ранга: нажатие вешает классу коробки `on`, и своя
// подсказка показывается ею, а не браузером. Цель касания держат стили,
// вырастая до 24 точек пустым слоем поверх значка.
//
// Словами тут стоит причина остановки, а не вся строка подсказки колонки:
// круг и возраст на телефоне и так стоят при слове этапа, а причина нигде
// больше не видна. Заодно эти слова не стареют между опросами доски, и
// минутный тик возраста их не касается.
function stageMark(row, cls, word) {
  const wrap = el("span", "mtip");
  const btn = el("button", cls, word);
  btn.type = "button";
  const said = stageNote(row) || stageWord(row);
  // Родной подсказки браузера у кнопки нет: свою коробку она бы задваивала, а
  // подсказку колонки с кругом, возрастом и состоянием сессии перебивала бы
  // собой. Чтение с экрана держит aria-label, тот же приём стоит у слагаемых
  // ранга (замечание 10 ревью).
  btn.setAttribute("aria-label", said);
  btn.setAttribute("aria-expanded", "false");
  if (cls === "hg" || cls === "hgf") {
    // Часы рисует значок разметки, а не рамки в стилях: коробка с чертой
    // посередине на часы не походила («значок ожидания не похож на часы»,
    // замечание 5 приёмки второго круга). Значок i-wait это циферблат с двумя
    // стрелками, тот же самый, что уже стоит в ленте уведомлений: песочные
    // часы (i-glass) на обычные часы не походили («значок ожидания заменить
    // на обычные часы с циферблатом и стрелками, а не песочные», замечание 1
    // приёмки третьего круга). Класс на значке свой: по нему его находит
    // стенд разметки и берут размеры стили.
    const glass = icon("i-wait");
    glass.setAttribute("class", "gico");
    btn.append(glass);
  }
  const box = el("span", "mtipbox", said);
  box.setAttribute("role", "tooltip");
  btn.addEventListener("click", (ev) => {
    // Нажатие держит подсказку открытой и не уводит внутрь задачи: строка
    // списка целиком кликабельна, и без этого пометка открывала бы задачу.
    ev.stopPropagation();
    const on = wrap.classList.toggle("on");
    btn.setAttribute("aria-expanded", on ? "true" : "false");
  });
  wrap.append(btn, box);
  return wrap;
}

// Возраст этапа словами, с кругом впереди при повторном заходе. Тот же счёт,
// что раньше собирал stageChip, теперь общий для колонки строки и шапки формы.
// У закрытого этапа возраст считается от конца и так и называется: «закрыт
// 2 ч 10 мин назад».
function stageAgeText(since, round, now, closed) {
  let age = workAge(since, now);
  if (!age) return "";
  if (closed) age = "закрыт " + age + " назад";
  return round > 1 ? "круг " + round + ", " + age : age;
}

// Компактный возраст рядом со словом этапа: до часа минуты, после часа
// только часы без минут, круг сюда не идёт вовсе, он остаётся только в
// подсказке колонки (замечание 2 приёмки третьего круга). Формат короче
// workAge нарочно: тот держит место под «2 ч 10 мин», а тут задача поместиться
// рядом со словом, которое не режется никогда.
function stageAgeCompact(since, now) {
  if (!since) return "";
  const mins = Math.floor((now / 1000 - since) / 60);
  if (mins < 1) return "меньше минуты";
  if (mins < 60) return mins + " мин";
  const hours = Math.floor(mins / 60);
  if (hours < 24) return hours + " ч";
  return Math.floor(hours / 24) + " дн";
}

// Место, которое пометка ожидания (часы или «вы») отъедает у слова и возраста
// в колонке хода: у значка часов свой зазор и ширина, у метки «вы» свой зазор
// и подпись. Без учёта пометки возраст казался бы влезающим там, где для него
// места не остаётся.
function stageAgeMarkPx(row) {
  if (stageYours(row)) return 29;
  if (stageWaiting(row)) return 18;
  return 0;
}

// Влезает ли компактный возраст рядом со словом в колонку хода: настоящую
// ширину шрифта тут негде измерить (стенд без браузера, а в браузере колонка
// держит фиксированную лестницу), поэтому решение берёт число знаков и
// ширину знака у каждого шрифта колонки: 7.2 точки у слова (полужирный кегль
// 12.5) и 6.2 точки у возраста (моноширинный кегль 11). Слово занимает место
// первым, под возраст остаётся то, что осталось от 112 точек колонки.
const STAGE_AGE_COL_PX = 112;
const STAGE_AGE_WORD_PX = 7.2;
const STAGE_AGE_MONO_PX = 6.2;
const STAGE_AGE_GAP_PX = 6;
function stageAgeFits(word, ageText, markPx) {
  if (!ageText) return false;
  const used = (word || "").length * STAGE_AGE_WORD_PX + markPx + STAGE_AGE_GAP_PX;
  return used + ageText.length * STAGE_AGE_MONO_PX <= STAGE_AGE_COL_PX;
}

// Узел компактного возраста колонки хода: тот же класс stage-age, что и на
// форме, но свой формат и своё решение о видимости. На ноутбуке (narrow не
// передан) возраст прячется целиком, если не влезает рядом со словом; слово
// от этого не режется никогда, кромку на случай промаха берёт на себя сам
// возраст (правило .act2 b .stage-age в стилях). На телефоне (narrow=true)
// копия хода видна всегда тем же компактным словом: подсказки там нет, и
// прятать возраст решением JS незачем, а тесноту решает многоточие в стилях
// (замечание 2 приёмки третьего круга).
// У закрытого этапа (DK-1205) возраст тикает от конца: момент и признак
// кладёт stageTickData, а слово «закрыт» в колонку не идёт, о закрытии говорят
// серый цвет и полный текст подсказки.
function stageAgeCompactNode(row, narrow) {
  const now = Date.now();
  const text = stageAgeCompact(stageTickFrom(row), now);
  const node = el("em", "stage-age", text);
  stageTickData(node, row);
  node.dataset.stageCompact = "1";
  if (!narrow) {
    const word = stageWord(row) || "";
    const markPx = stageAgeMarkPx(row);
    node.dataset.stageFit = "1";
    node.dataset.stageWord = word;
    node.dataset.stageMarkPx = String(markPx);
    node.hidden = !stageAgeFits(word, text, markPx);
  }
  return node;
}

// Лента из восьми делений по этапам работы: пройденные серые, текущее цветом
// группы, у брошенной сплошным красным. Свечение стоит на делении row.stage,
// а у ожидания на делении row.stage_at (макет 2a).
function stageRail(row, cls) {
  const seg = el("span", "seg");
  const idx = STAGE_ORDER.indexOf(stageWord(row));
  STAGE_ORDER.forEach((_, i) => {
    let mark = "";
    if (idx >= 0) {
      if (i < idx) mark = "done";
      else if (i === idx) mark = cls === "k-gone" ? "now gone" : "now";
    }
    seg.append(el("i", mark));
  });
  return seg;
}

// Тик возраста этапа: раз в минуту, а не полной перерисовкой строки на каждый
// опрос доски. Опрос сам меняет этап раз в пять секунд, но ageSince округляет
// до минут, и более частый пересчёт ничего бы не поменял на экране, а
// перерисовка строки увела бы фокус и прервала перетаскивание очереди.
// Узел находит себя по data-stage-since, и живёт он, пока стоит в дереве:
// пропавшую строку следующий обход просто не найдёт.
function tickStageAges() {
  const now = Date.now();
  document.querySelectorAll(".stage-age").forEach((node) => {
    const since = Number(node.dataset.stageSince);
    // Компактный узел колонки хода (табличная ячейка и копия для телефона,
    // stageAgeCompactNode) несёт свой формат без круга и, на ноутбуке, своё
    // решение о видимости: пересчитать его тиком надо тем же порядком, каким
    // он собран при отрисовке (замечание 2 приёмки третьего круга).
    if (node.dataset.stageCompact) {
      const text = stageAgeCompact(since, now);
      node.textContent = text;
      if (node.dataset.stageFit) {
        node.hidden = !stageAgeFits(node.dataset.stageWord || "",
          text, Number(node.dataset.stageMarkPx || "0"));
      }
      return;
    }
    const round = Number(node.dataset.stageRound || "0");
    node.textContent = stageAgeText(since, round, now, node.dataset.stageClosed === "1");
  });
  // Возраст на ноутбуке стоит в подсказке колонки, и тикать он обязан там же:
  // подсказка, собранная один раз при отрисовке, к вечеру называла бы утренние
  // минуты. Слова подсказки лежат на самом узле, поэтому строку тут не надо
  // собирать заново из задачи, которой у тика нет.
  document.querySelectorAll(".stage-tip").forEach((box) => {
    const bits = [box.dataset.stageHead || ""];
    const age = stageAgeText(Number(box.dataset.stageSince),
      Number(box.dataset.stageRound || "0"), now, box.dataset.stageClosed === "1");
    if (age) bits.push(age);
    if (box.dataset.stageTail) bits.push(box.dataset.stageTail);
    const note = box.dataset.stageNote;
    box.title = bits.filter(Boolean).join(", ") + (note ? "; " + note : "");
  });
}
pollEvery(60000, tickStageAges, true);

// Подсказка колонки с памятью о своих словах: тик выше пересчитывает в ней
// возраст, не спрашивая задачу заново.
function stageTipNode(box, row) {
  box.classList.add("stage-tip");
  box.title = stageTip(row, Date.now());
  box.dataset.stageHead = stageWord(row) || "";
  box.dataset.stageTail = stageTail(row);
  box.dataset.stageNote = stageNote(row);
  stageTickData(box, row);
  return box;
}

// Данные тика на узле: момент отсчёта, круг и признак закрытого этапа. Тик
// читает их с узла и задачу заново не спрашивает.
function stageTickData(node, row) {
  const from = stageTickFrom(row);
  if (!from) return;
  node.dataset.stageSince = String(from);
  node.dataset.stageRound = String(row.stage_round || 0);
  if (stageClosed(row)) node.dataset.stageClosed = "1";
}

// Возраст этапа с тикающим узлом: общий для колонки строки и шапки формы.
function stageAgeNode(tag, row) {
  const node = el(tag, "stage-age", stageAgeText(stageTickFrom(row), row.stage_round, Date.now(), stageClosed(row)));
  stageTickData(node, row);
  return node;
}

// Колонка хода строки списка (макет DK-1119, вариант 2a листа «14 Этап
// задачи, ход 2»): слово этапа цветом словаря, рядом возраст моноширинным,
// под ними лента из восьми делений. Пусто у строки без записи этапа: сетку
// колонки это не ломает, ячейка таблицы просто остаётся пустой. Второй точки
// тут нет: состояние сессии, как и раньше, несёт точка у номера строки, а эта
// колонка только слово, возраст и лента (решение человека).
//
// Вызывается дважды на строку: без narrow для отдельной ячейки на ноутбуке, с
// narrow=true для копии внутри заголовка на телефоне (DK-1119, ход по
// замечанию ревью первого круга). Разница только в возрасте: на ноутбуке круг
// стоит в подсказке, а компактный возраст виден, только если есть место рядом
// со словом (замечание 2 приёмки третьего круга); слово этапа при этом не
// режется никогда. На телефоне подсказки нет, и возраст тем же компактным
// словом виден всегда.
//
// Закрытый этап (DK-1205) идёт серым словом с возрастом от конца, пульса у
// него нет: сессии за ним не бывает, а слова о голове задачи стоят в
// подсказке.
function stageColumn(row, narrow) {
  if (!row.stage) return null;
  const cls = stageKindClass(row);
  const live = row.stage_session === "сессия жива";
  const box = stageTipNode(el("span", "act2 " + cls + (live ? " live" : "")), row);
  const b = el("b");
  b.append(el("span", "w", stageWord(row)));
  for (const mark of stageMarks(row)) b.append(mark);
  b.append(stageAgeCompactNode(row, narrow));
  box.append(b, stageRail(row, cls));
  return box;
}

// Шапка «сейчас» и степпер формы задачи (макет DK-1119, вариант 2b): чип
// stageChip снят целиком, крупное слово этапа с точкой сессии перед ним и
// круг с возрастом стоят шапкой, а восемь этапов подписаны в степпере под
// ней. «Кто ведёт» из макета сюда не попал: модель и определение исполнителя
// за этапом не входят в поля row.stage* (stage, stage_since, stage_round,
// stage_session, stage_at). При ожидании наблюдения рядом видна его причина.
function taskStatusFormBlocks(row) {
  const auditWait = row.audit_wait;
  let audit = null;
  if (auditWait) {
    audit = el("div", "hint audit-wait");
    audit.setAttribute("role", "status");
    audit.append(el("b", "", "Аудит ждёт независимого наблюдения"), document.createTextNode(
      ". " + auditWait.rule + " / " + auditWait.object + " / " + auditWait.check +
      ". " + auditWait.reason + " Закрыто целей " + auditWait.closed + " из " + auditWait.targets_total +
      ". Подпроверок с ограничением " + auditWait.analyzer_limited_checks + ". " +
      (auditWait.observation_failed_checks ? "Подпроверок с отказом наблюдения " + auditWait.observation_failed_checks + ". " : "") +
      auditWait.next));
  }
  if (!row.stage) return audit ? [audit] : [];
  const cls = stageKindClass(row);
  const live = row.stage_session === "сессия жива";
  const header = el("div", "now2 " + cls + (live ? " live" : ""));
  const big = el("span", "big");
  const dot = el("i");
  if (row.stage_session && row.stage_session.indexOf("молчит") >= 0) dot.className = "quiet";
  const hint = stageTail(row) || stageNote(row);
  if (hint) dot.title = hint;
  big.append(dot, document.createTextNode(stageWord(row)));
  header.append(big);
  // Метка «вы» и песочные часы те же, что в строке списка, только крупнее: на
  // форме они стоят при слове, а причина остановки приходит подсказкой точки.
  for (const mark of stageMarks(row, true)) header.append(mark);
  header.append(stageAgeNode("span", row));
  const steps = el("div", "step2 " + cls);
  const idx = STAGE_ORDER.indexOf(stageWord(row));
  STAGE_ORDER.forEach((name, i) => {
    let mark = "s";
    if (idx >= 0) {
      if (i < idx) mark = "s dn";
      else if (i === idx) mark = cls === "k-gone" ? "s on gone" : "s on";
    }
    const s = el("span", mark);
    s.append(el("i"), el("span", "", name));
    steps.append(s);
  });
  const blocks = [header, steps];
  // Брошенная сессия и закрытый этап без головы это один и тот же обрыв
  // конвейера с двух сторон: там сессия умерла посреди этапа, тут этап сдан,
  // а следующий открывать некому. Подсказка под степпером у обоих одна.
  if (audit) {
    blocks.push(audit);
  } else if (cls === "k-gone") {
    const hintLine = el("div", "hint");
    hintLine.append(document.createTextNode("Сессии нет " + workAge(row.stage_since, Date.now()) + ". "),
      el("b", "", "Взять в работу"),
      document.createTextNode(" заведёт новую с этого этапа."));
    blocks.push(hintLine);
  } else if (stageClosed(row) && row.stage_head === "головы нет") {
    const hintLine = el("div", "hint");
    hintLine.append(document.createTextNode("Этап закрыт " + workAge(row.stage_end, Date.now()) + " назад, головы нет. "),
      el("b", "", "Взять в работу"),
      document.createTextNode(" заведёт новую с этого этапа."));
    blocks.push(hintLine);
  }
  return blocks;
}

// Обратный отсчёт до срока: те же слова, что у возраста работы, только вперёд.
// Возраст момента, отстоящего назад на остаток, и есть сам остаток, поэтому
// счёт тут один на оба направления.
function waitLeft(until, now) {
  if (!until) return "";
  const left = until - Math.floor(now / 1000);
  if (left <= 0) return "срок вышел";
  return workAge(Math.floor(now / 1000) - left, now);
}

// Подпись ожидания: состояние словом и обратный отсчёт до срока. Срок знает
// только первый источник, признак ожидания; у парковки и у повода из журнала
// его нет вовсе, и приписывать им отсчёт значило бы выдумывать знание.
function waitWords(w, now) {
  if (!w || !w.state) return "";
  const left = waitLeft(w.until, now);
  return left ? w.state + ", " + left : w.state;
}

// Чип ожидания человека: поле waiting строки доски (LLD DK-430, решение 4).
// Источник стоит в подсказке рядом с вопросом: «спросил агент» и «повод из
// журнала уведомителя» это разной точности знание, и на чипе видно, какое.
function waitChip(row) {
  const w = row.waiting;
  if (!w || !w.state) return null;
  const chip = el("span", "chip c-wait", waitWords(w, Date.now()));
  const qs = w.questions || [];
  const tip = "Ждут человека, источник: " + (w.note || "не назван") + "." +
    (qs.length ? " Вопрос: " + qs.join("; ") : "");
  return withTip(chip, tip);
}

// Чип открытых развилок: поле forks строки задачи (LLD DK-552, решение 2).
// Ровно эти развилки держат старт задачи и её закрытие, поэтому чип стоит в
// одной полосе с состоянием строки, а не в тексте постановки: вопрос адресован
// человеку, и увидеть его надо до того, как за задачу сядет исполнитель.
// Вопросы и рекомендации идут подсказкой, на чипе остаётся счёт.
function forkChip(row) {
  const forks = row.forks || [];
  if (!forks.length) return null;
  const said = forks.length === 1
    ? "развилка: " + forks[0].name
    : "развилки: " + forks.length;
  const chip = el("span", "chip c-wait", said);
  const tip = "Ждут ответа человека, до ответа задача не стартует и не закрывается. " +
    forks.map((f) => "«" + f.name + "»: " + (f.question || "вопрос не записан") +
      (f.hint ? " (рекомендация: " + f.hint + ")" : "")).join("; ");
  return withTip(chip, tip);
}

// Чип взвода: поле arm строки доски (решение 1 LLD DK-933). Три состояния
// взведённой строки и четвёртое, свободное, считает taskctl, и чип только
// выбирает по разряду вид метки. Своих слов у него нет: пометку утилиты он
// отдаёт подсказкой целиком, а на чипе оставляет разряд.
//
// Разряд «отказ» стоит красным, а не зелёным: готовая строка, которой обход
// отказал по ёмкости, единственная из трёх, где человеку есть что сделать, и
// сливаться с просто готовой она не должна.
const ARM_CHIP = {
  "ждёт": { word: "взвод: ждёт", cls: " c-after" },
  "готова": { word: "взвод: готова", cls: " c-check" },
  "отказ": { word: "взвод: отказ", cls: " c-block" },
  "рукой": { word: "старт рукой", cls: "" },
};

function armChip(row) {
  const arm = row.arm;
  if (!arm || !arm.state) return null;
  const said = ARM_CHIP[arm.state];
  if (!said) return null;
  return withTip(el("span", "chip" + said.cls, said.word), arm.note || said.word);
}

function rowChips(project, row) {
  const chips = [];
  // Своего чипа у признака работы нет: идущую работу говорит кружок у номера,
  // а кончившуюся не говорит никто. Чип «сессии нет» отсюда снят, он занимал
  // место в каждой строке In progress и не звал ни к какому действию
  // (замечание пользователя).
  // Чипа «цель» в строке нет: слово «Цель:» стоит первым в самом заголовке, и
  // чип повторял его же, отнимая у заголовка место (замечание 9 приёмки).
  if (row.type && row.type !== "task") chips.push(el("span", "chip", row.type));
  if (row.p === "P0" || row.p === "P1") chips.push(el("span", "chip c-p1", row.p));
  if (row.cost && row.cost !== "-") chips.push(el("span", "chip", row.cost));
  const due = dueChip(row);
  if (due) chips.push(due);
  const ctl = controlChip(row);
  if (ctl) chips.push(ctl);
  // Маркер [после ...] со строки доски назван теми же словами, что и блок
  // зависимостей: «после DK-248» требовало достроить, кто кого ждёт.
  // Держащая задача это дорога до неё, а не подпись: строка стоит в Blocked
  // ярусом «ждут задач», и первый же вопрос к ней «а что там с DK-311».
  // Держащих бывает несколько, и чип на каждую свой.
  for (const dep of row.after || []) {
    const chip = el("button", "chip clicky c-after", "после " + dep);
    chip.type = "button";
    chip.addEventListener("click", (ev) => {
      ev.stopPropagation();
      goKeepingChat(project + "/" + dep);
    });
    chips.push(withTip(chip, "строка ждёт задачу " + dep + ", нажатие открывает её"));
  }
  // Чипа ожидания в строке доски нет: то же самое состояние стоит кружком у
  // номера, а слова к нему приходят подсказкой. Два указателя на одно
  // состояние съедали строку, в которой и так тесно (замечание пользователя).
  // На экране задачи чип остаётся: там место есть, и читают его глазами, а не
  // наводят мышь.
  // Причина провала и причина блока это фразы человека, а не слово-метка: в
  // строке они режутся кромкой, а целиком приходят подсказкой. Нерезаный чип
  // уносил строку за край экрана, и раздел уезжал вбок горизонтальной
  // прокруткой (замечание пользователя про мобильный вид).
  if (row.fail) chips.push(withFull(el("span", "chip c-block cwhy", "провал: " + row.fail), row.fail));
  if (row.block) chips.push(withFull(el("span", "chip c-block cwhy", "блок: " + row.block), row.block));
  // Чипов «ждёт вашей приёмки» и «агент проверит сам» в строке нет: то же
  // несёт колонка хода, где у проверки за человеком слово «проверка» стоит
  // оранжевым с меткой «вы» (замечание 9 приёмки).
  // Взвод идёт последним: вопрос «стартует ли строка сама» задают уже после
  // того, как прочли, что это за строка.
  const arm = armChip(row);
  if (arm) chips.push(arm);
  return chips;
}

// Вид приёмки чипом на форме задачи: «mixed, глаза» это вид и барьер вместе,
// они читаются одной парой слов. Чипы «ждёт вашей приёмки» и «агент проверит
// сам» сняты и тут: они говорили о том же, о чём шапка этапа со словом
// «проверка» и меткой «вы», и повторяли её длиннее (замечание 9 приёмки). В
// строке списка вида приёмки нет вовсе: он свойство задачи, а не её хода, и
// заголовку там нужнее место.
function acceptChip(row) {
  if (!row.accept) return null;
  const said = row.accept + (row.barrier ? ", " + row.barrier : "");
  const bits = ["вид приёмки: " + row.accept];
  if (row.barrier) bits.push("барьер: " + row.barrier);
  for (const note of row.notes || []) {
    if (/^код слит/.test(note) || /^без выката/.test(note)) bits.push(note);
  }
  return withTip(el("span", "chip", said), bits.join(", ") + ".");
}

// Чип глубины рядом с приоритетом (DK-1570, макет показа уровня): уровень
// текущей или последней работы строки из записи этапа. Без записи уровня чипа
// нет вовсе, молчание тут честнее пустой ступени.
function effortChip(row) {
  if (!row.effort) return null;
  return withTip(el("span", "chip lvl", row.effort),
    "Глубина размышления текущей или последней работы: " + row.effort + ".");
}

// Чип срока строки доски: дата приезжает полем due из суффикса заголовка
// «[срок: ...]» (DK-1464). Просроченный срок стоит красным, как провал
// проверки, сегодняшний жёлтым: горящая строка видна с одного взгляда, до
// этого даты жили в стороннем планировщике. Срок не трогает ранг и порядок
// строк, он только группирует и подсвечивает (развилка «срок-ранг»).
function dueChip(row, now) {
  const due = row.due || "";
  if (!due) return null;
  const t = new Date(now || Date.now());
  const pad = (n) => String(n).padStart(2, "0");
  const iso = t.getFullYear() + "-" + pad(t.getMonth() + 1) + "-" + pad(t.getDate());
  const cls = due < iso ? " c-block" : (due === iso ? " c-wait" : "");
  const chip = el("span", "chip" + cls, "до " + due.slice(8, 10) + "." + due.slice(5, 7));
  const days = Math.round((Date.parse(due) - Date.parse(iso)) / 86400000);
  const left = days > 0 ? "осталось " + days + " " + plural(days, "день", "дня", "дней")
    : (days === 0 ? "срок сегодня"
      : "просрочен на " + (-days) + " " + plural(-days, "день", "дня", "дней"));
  return withTip(chip, "Срок строки " + due + ", " + left + ". Правится на экране задачи.");
}

// Чип контроля строки: за сколько дней до срока поднимается проверка работ
// (DK-1470). Число приезжает полем control из суффикса «[контроль: N]», ноль
// значит «в сам день срока». Просроченный контроль стоит красным рядом с
// красным сроком: у горящей строки с контролем на экране задачи кнопка
// «дожать».
function controlChip(row) {
  if (row.control == null) return null;
  const overdue = row.due && row.due < isoDay(new Date());
  const chip = el("span", "chip" + (overdue ? " c-block" : ""), "контроль: " + row.control);
  return withTip(chip, "Проверка работ за " + row.control + " " +
    plural(row.control, "день", "дня", "дней") + " до срока" +
    (overdue ? ", срок вышел: на экране задачи кнопка «дожать»" : "") +
    ". Правится на экране задачи.");
}

// Просроченный контроль строки в работе: только у него стоит кнопка «дожать»,
// контроль до окна тика поднимает сторожок сам, а Check и Blocked живут своей
// механикой.
function controlOverdue(row) {
  if (row.control == null || !row.due) return false;
  if (row.sect !== "in-progress" && row.sect !== "backlog") return false;
  return row.due < isoDay(new Date());
}

// Разбор ранга строки парами «имя, значение»: пять показателей по RANKING.md,
// а у строки с хвостом поправок ещё своя сумма, бонус за цену и подтяжка итога
// с ID источника. Поправки считает taskctl, счёта тут нет.
//
// Разбор один на оба читателя строки, на всплывающий блок для глаз и на
// aria-label кнопки для читалки экрана. Своим списком слов aria-label уже
// разошёлся с блоком: блок называл поправки, а читалка слышала «ранг 64,
// слагаемые», перечисленные на 38, и разницу ей не объяснял никто (замечание
// ревью DK-650).
function rankRows(row, parts) {
  const rows = RANK_PARTS.map((one, at) => [one.name, String(parts[at])]);
  const own = typeof row.r_own === "number" ? row.r_own : row.r;
  if (own === row.r) return rows;
  rows.push(["Своя сумма", String(own)]);
  for (const adj of row.adjustments || []) {
    rows.push(adj.from
      ? ["Подтянут от", adj.from]
      : ["Цена " + (adj.name || ""), (Number(adj.delta) > 0 ? "+" : "") + Number(adj.delta)]);
  }
  return rows;
}

// Ранг в строке это одна сумма, а слагаемые приходят всплывающим блоком: пять
// показателей по RANKING.md именем и числом, под ними итог.
//
// Подсказок тут было две, и человек забраковал обе разом: «одна появляется
// непосредственно в строке сразу и наползает на контент следующей колонки, а
// вторая всплывающая, которая появляется через секунду». Первой была строка
// слагаемых, разворачивавшаяся прямо в ячейке; второй родная подсказка
// браузера, у которой своя задержка и свой вид. Осталась одна, своя: встаёт
// поверх строки, ничего в ней не двигает и показывается без выжидания.
//
// Ранг стоит и ячейкой строки доски, и припиской в выдаче поиска, а это две
// разные разметки: в таблице это td, в обычном списке span.
function rankCell(row, tag) {
  const parts = row.r_parts || [];
  const cell = el(tag || "span", "rank");
  const sum = el("button", "rsum", String(row.r));
  sum.type = "button";
  cell.append(sum);
  if (parts.length !== RANK_PARTS.length) return cell;
  // Имена показателей берутся из того же списка, каким ранг правят на экране
  // задачи: вторая копия имён разошлась бы с RANKING.md молча. Строка без
  // хвоста поправок этих строк не носит, и текст остаётся прежним.
  const rows = rankRows(row, parts);
  const said = rows.map((one) => one[0] + " " + one[1]).join(", ");
  sum.setAttribute("aria-expanded", "false");
  sum.setAttribute("aria-label", "ранг " + row.r + ", слагаемые: " + said);
  const tip = el("div", "rtip");
  tip.setAttribute("role", "tooltip");
  const line = (name, num, cls) => {
    const one = el("div", "rtl" + (cls ? " " + cls : ""));
    one.append(el("span", "rtn", name), el("span", "rtv", String(num)));
    return one;
  };
  for (const one of rows) tip.append(line(one[0], one[1]));
  tip.append(line("Ранг", row.r, "rtsum"));
  cell.append(tip);
  sum.addEventListener("click", (ev) => {
    // Нажатие держит блок открытым и не уводит внутрь задачи: на телефоне
    // наведения нет, и это единственный способ увидеть слагаемые.
    ev.stopPropagation();
    const on = cell.classList.toggle("on");
    sum.setAttribute("aria-expanded", on ? "true" : "false");
  });
  return cell;
}

// Действие зависит от статуса строки: из Backlog задачу выполняют, начатую
// продолжают, проверенную закрывают. Подпись кнопки идёт от той же секции, по
// которой сервер собирает промпт конвейеру, иначе кнопка обещала бы одно, а
// агент получал другое.
//
// Подписи тут короткие в одно слово: на телефоне кнопка стоит своей строкой, и
// «Проверить и закрыть» занимала её половину («кнопки слишком длинные»,
// замечание пользователя). Закрытие из подписи ушло, а не пропало: о нём
// говорит подсказка кнопки, и оно следствие проверки, а не второе действие.
const ACTION_BY_SECT = { "in-progress": "Продолжить", check: "Проверить" };

function actionLabel(sect) {
  return ACTION_BY_SECT[sect] || "Выполнить";
}

// Статус задачи русским словом: ключи секций приходят с доски
// (taskctl list --json), а на экране статус зовётся так, как о нём говорят.
// Словарь один на весь клиент: два перевода одного ключа разошлись бы врозь.
// Словарь состояний работы: одно слово на весь дашборд. Прежде одно и то же
// состояние звалось в трёх местах по-разному («работает» в табе сессий,
// «tmux-сессия активна» на форме задачи, «активна» в снимке tmux), и человек
// читал их как разные вещи (замечание пользователя). Машинные состояния
// приезжают полем live, а переводит их только этот словарь.
const LIVE_WORD = {
  busy: "активна",
  waiting: "ждёт ответа",
  idle: "простаивает",
  dead: "сессии нет",
};

const SECT_WORD = {
  backlog: "в очереди",
  "in-progress": "в работе",
  check: "на проверке",
  blocked: "заблокирована",
};

// Подписки машины: список приезжает ручкой /api/harnesses, а собирает его
// agentctl. Имён харнесов в клиенте нет ни одного, как и в сервере: третья
// подписка появится в списке сама, стоит ей включиться на машине.
let harnessView = null;

// Список читается на каждой сборке экрана, а не один раз на загрузку: своего
// состояния клиент между обновлениями не держит нигде, и включённая на машине
// подписка обязана появиться в кнопке без перезагрузки страницы. Стоит это
// одного запроса, подпроцесс за ним держит память процесса на стороне сервера.
// Ждёт его экран только в первый раз, когда показать всё равно нечего: дальше
// список перечитывается в стороне, а кнопка собирается тем, что было верно
// мгновение назад. Ожидание на каждом переходе стоило человеку круга по сети
// перед формой задачи (замер poc_bench_task).
async function loadHarnesses() {
  const going = api("/api/harnesses").then((r) => {
    harnessView = r.ok ? r.body
      : { harnesses: [], note: r.body.error || "список подписок не прочитан (" + r.status + ")" };
  });
  if (harnessView) {
    going.catch(console.error);
    return;
  }
  await going;
}

function harnesses() {
  return (harnessView && harnessView.harnesses) || [];
}

// Подписка по умолчанию: на неё идёт широкая часть кнопки. Признак ставит
// машинный слой, а без признака берётся первая в списке, чтобы кнопка работала
// и на полураскрытом конфиге.
// TIER_VERDICT это не ярус, а отказ от выбора: назначает его тогда вердикт
// agentctl pick на стороне сервера, как и велит правило доски. Стоит он первым
// у запуска задачи и выбран там по умолчанию; у цели и у разбора черновика
// вердикта нет, там по умолчанию pro.
const TIER_VERDICT = "вердикт";

// RUN_TIER это ярус по умолчанию для работ, которые заказывает сам дашборд.
// Разбор черновика это работа среднего веса: верхний ярус ей не нужен, а
// дефолт клиента бывает как раз верхним (замечание пользователя).
const RUN_TIER = "pro";

// Ярусы раскладки машины. Лестница у подписок одна и та же (mini, base, pro,
// max), а модель под ярусом своя, поэтому список собирается с подписки по
// умолчанию, а недостающее добирается у соседей: короткая лестница одной
// подписки не должна отнимать выбор у остальных.
function harnessTiers() {
  const out = [];
  const list = harnesses();
  const own = list.find((h) => h.default);
  for (const h of own ? [own].concat(list) : list) {
    for (const m of h.models || []) {
      if (m.tier && !out.includes(m.tier)) out.push(m.tier);
    }
  }
  return out;
}

function harnessDefault() {
  const list = harnesses();
  return ((list.find((h) => h.default) || list[0] || {}).name) || "";
}

// Кнопка запуска с выбором подписки (макет «Кнопка запуска», LLD DK-328,
// решение 3). Широкая часть поднимает работу на подписке по умолчанию, то есть
// частый путь не подорожал ни на одно нажатие; узкая открывает список, и
// нажатие на строку списка запускает работу на ней же, без второго нажатия.
// Выбор действует на один запуск, а не на экран: две работы рядом идут на
// разных подписках, и переключателя-настройки для этого не нужно.
// tip называет заказ дословно (orderHint), afterOk это экран, куда ведёт
// удачный запуск: пусто на строке списка, где человек нарочно остаётся на
// доске (DK-316), и заполнено на экране задачи, откуда до DK-286 нажатие
// вело в никуда.
// Строка Check закрывается одной кнопкой и без выбора подписки: нажатие
// человека на строке с его приёмкой это и есть его согласие, а подписка у
// задачи уже своя, та, на которой её начинали. Кнопка называет её подсказкой,
// чтобы человек знал, чем пойдёт закрытие (решение пользователя).
function checkPin(row) {
  if (!row || row.sect !== "check") return "";
  return row.harness || harnessDefault() || "";
}

function mixedCheckIntent(sect, accept) {
  return sect === "check" && accept === "mixed" ? "check" : "";
}

function checkTip(row) {
  const pin = checkPin(row);
  const how = pin ? "Закрытие пойдёт подпиской " + pin +
    (row.harness ? " (на ней задачу и вели)." : " (подписка по умолчанию: чем вели задачу, машина не помнит).")
    : "";
  if (row.accept === "mixed") {
    const mixed = "После проверки выката нажатие подтверждает вашу приёмку и закрывает задачу.";
    return pin ? mixed + " Если проверка ещё нужна, она пойдёт подпиской " + pin + "." : mixed;
  }
  const who = row.accept === "user" ? "Нажатие подтверждает вашу приёмку и закрывает задачу."
    : "Проверку прогонит агент и закроет строку.";
  return how ? who + " " + how : who;
}

// Уровни глубины размышления: пять ступеней от low до max. Список общий с
// agentctl pick, а max маппинг там не выдаётся вовсе, и дотягивается до него
// только рука на ползунке.
const EFFORT_LEVELS = ["low", "medium", "high", "xhigh", "max"];

// Проценты окна и недели для строки модели, вместе со свежестью снимка. Число
// в строку не идёт: подпись метра это окно, а точный процент и даты сброса
// читаются в блоке квоты. Снимка нет, и метр не рисуется вовсе: пустая полоска
// читалась бы нулём, а ноль у остатка это «лимит исчерпан».
function modelMeterPcts(harnessName) {
  const out = { win: null, week: null, age: "", stale: "" };
  const snap = quotaEvery(quotaView).find((q) => q.name === harnessName) || null;
  // Съёмщика у подписки нет, и молчать об этом значило бы показать строку без
  // причины пустых полосок: подсказка называет это словами из блока квот.
  if (!snap || snap.missing) {
    out.stale = (snap && snap.note) || "снимка нет";
    return out;
  }
  if (snap.plan) out.win = snap.plan.pct;
  for (const b of snap.buckets || []) {
    if (typeof b.used_pct !== "number") continue;
    if (/^window5h/.test(b.name)) out.win = b.used_pct;
    if (/^week_all/.test(b.name)) out.week = b.used_pct;
  }
  if (snap.age) out.age = "снимок " + snap.age + " назад";
  else if (snap.stale) out.stale = snap.note || "возраст снимка неизвестен";
  return out;
}

// Строка модели внутри группы подписки (DK-1570, свёртка меню): ступень
// лестницы agentctl harness, имя и чип яруса. Подписку называет строка группы,
// и повторять её в чипе значило бы читать одно и то же дважды. У строки сверх
// лестницы яруса нет, и чипа у неё тоже нет.
function modelMenuRow(m) {
  const row = el("div", "hrow mrow");
  row.dataset.model = m.model;
  row.dataset.harness = m.harness || "";
  // Набор ступеней глубины строки едет атрибутом: по нему панель перерисовывает
  // шкалу под выбранную строку и стенды сверяют состав (DK-1570, шкала v4).
  row.dataset.levels = JSON.stringify(m.levels || []);
  row.append(el("span", "hname", m.model));
  if (m.tier) row.append(el("span", "hchip", m.tier));
  return row;
}

// Строка группы это подписка из ответа ручки (DK-1570, свёртка меню): имя,
// шеврон раскрытия и обе полоски её квот, окно 5ч и неделя. У двух подписок
// одного вида две строки группы, и квоты у каждой свои. Свежесть снимка стоит
// подсказкой: подписку выбирают по остатку, и его возраст со строки группы
// пропадать не должен, как не пропадал прежде со строки модели.
function modelGroupRow(name) {
  const row = el("div", "grow");
  row.dataset.group = name;
  row.append(el("span", "gcar"), el("span", "gdot"), el("span", "gname", name));
  const pcts = modelMeterPcts(name);
  const meters = el("span", "hmeters");
  for (const pair of [["5ч", pcts.win], ["нед", pcts.week]]) {
    if (pair[1] === null || pair[1] === undefined) continue;
    const one = el("span", "hmt", pair[0]);
    const meter = el("span", "meter");
    const fill = el("i", meterClass(pair[1]));
    fill.style.width = Math.max(0, Math.min(100, pair[1])) + "%";
    meter.append(fill);
    one.append(meter);
    meters.append(one);
  }
  row.append(meters);
  withTip(row, ["подписка " + name, pcts.age || pcts.stale].filter(Boolean).join(", "));
  return row;
}

// Ползунок глубины размышления (макет «Меню модели и глубины», шкала v4).
// Ступени берёт у выбранной строки: семья модели называет свой набор, и шкала
// рисуется по нему, а не по общему перечню пяти. Вердикт вне набора поднимается
// до ближайшей ступени набора сверху по EFFORT_LEVELS, и кольцо стоит на этой
// ступени. Бегунок стоит на выбранной ступени, а пока руку не приложили, на
// самом вердикте. Выбранное живёт у того, кто меню собрал, через get и set:
// пустой ответ get значит «вердикт», и в заказ тогда едет пустое поле.
function effSlider(opts) {
  const root = el("div", "eff");
  const marks = el("div", "effmarks");
  const track = el("div", "efftrack");
  let dots = [];
  let btns = [];
  let verdict = opts.verdict || "";
  let levels = (opts.levels && opts.levels.length ? opts.levels : EFFORT_LEVELS).slice();
  // Вердикт вне набора поднимается до ближайшей ступени набора сверху: medium
  // на наборе low, high, max это high, xhigh на том же наборе это max.
  const ring = () => {
    if (!verdict) return "";
    if (levels.includes(verdict)) return verdict;
    const at = EFFORT_LEVELS.indexOf(verdict);
    if (at < 0) return "";
    for (let k = at + 1; k < EFFORT_LEVELS.length; k++) {
      if (levels.includes(EFFORT_LEVELS[k])) return EFFORT_LEVELS[k];
    }
    return "";
  };
  const chosen = () => opts.get() || ring() ||
    (levels.includes("high") ? "high" : levels[levels.length - 1] || "");
  const paint = () => {
    const lv = chosen();
    const i = Math.max(0, levels.indexOf(lv));
    root.style.setProperty("--n", String(levels.length));
    root.style.setProperty("--step",
      levels.length > 1 ? (100 / (levels.length - 1)) + "%" : "0%");
    root.style.setProperty("--sel", String(i));
    for (const b of btns) b.classList.toggle("on", b.dataset.level === lv);
    const r = ring();
    for (const d of dots) d.classList.toggle("verd", Boolean(r) && d.dataset.level === r);
  };
  const rebuild = () => {
    marks.replaceChildren();
    track.replaceChildren(el("span", "effrail"), el("span", "efffill"));
    dots = [];
    btns = [];
    levels.forEach((lv, i) => {
      const b = el("button", "effmark", lv);
      b.type = "button";
      b.style.setProperty("--i", String(i));
      b.dataset.level = lv;
      b.addEventListener("click", (ev) => {
        ev.stopPropagation();
        opts.set(lv);
        paint();
      });
      btns.push(b);
      marks.append(b);
      const d = el("span", "effdot");
      d.style.setProperty("--i", String(i));
      d.dataset.level = lv;
      dots.push(d);
      track.append(d);
    });
    track.append(el("span", "effthumb"));
    paint();
  };
  track.addEventListener("click", (ev) => {
    ev.stopPropagation();
    // Клик по дорожке округляется до ближайшей ступени: попасть меткой не
    // проще, чем пальцем в точку. Дорожка кончается на последней ступени
    // набора и за неё не тянется (макет шкалы v3).
    const box = track.getBoundingClientRect();
    if (!box || !box.width || levels.length < 2) return;
    const part = (ev.clientX - box.left) / box.width * (levels.length - 1);
    const i = Math.max(0, Math.min(levels.length - 1, Math.round(part)));
    opts.set(levels[i]);
    paint();
  });
  root.append(marks, track);
  rebuild();
  return {
    root,
    // Кольцо вердикта приезжает ответом ручки позже сборки меню.
    setVerdict(lv) {
      verdict = EFFORT_LEVELS.includes(lv) ? lv : "";
      paint();
    },
    // Набор ступеней меняется строкой меню: шкала перерисовывается целиком.
    setLevels(lv) {
      levels = (lv && lv.length ? lv : EFFORT_LEVELS).slice();
      rebuild();
    },
    // Перерисовка по текущему выбору вызывающего: сброс после запуска возвращает
    // бегунок на вердикт.
    repaint: paint,
  };
}

// Переключатель «Автоматически» стоит первой строкой списка моделей (DK-1570,
// замечание пользователя). Включённый отнимает у человека модель и глубину и
// оставляет ту пару, что поедет без него, выключенный возвращает ручной выбор.
// Наружу едет подпись и сама отметка: сброс после запуска обязан вернуть
// отметке включённое положение, а не только класс меню.
function autoSwitch(on, tell) {
  const wrap = el("label", "auto");
  wrap.append(el("span", "autotx", "Автоматически"));
  const box = el("input");
  box.type = "checkbox";
  box.checked = on;
  wrap.append(box, el("span", "sw"));
  withTip(wrap, "Автоматически: ручной выбор погашен, модель и уровень называет машина.");
  box.addEventListener("change", () => tell(box.checked));
  return { wrap, box };
}

// Тело выбора запуска: строки моделей, ползунок глубины и полоса исхода
// записи. Меню одно на все входы, стрелка у кнопки пуска, три точки строки,
// выбор модели в чате и кнопка груминга черновика (DK-1570), и собрано оно
// одной функцией нарочно: разъехавшись, входы отвечали бы на один вопрос
// по-разному.
//
// into это коробка, куда всё кладётся. now это выбранная пара «модель и
// подписка» для подсветки, пусто подсвечивает строку-умолчание лестницы.
// onModel меняет пару у того, кто меню собрал, getEffort и onEffort держат
// глубину. Вердикт это уровень из agentctl pick или пусто: пусто значит кольца
// нет, и ползунок стоит на high. auto включает переключатель «Автоматически»:
// он есть у формы задачи и у формы черновика, а в разговоре выбор остаётся
// ручным (замечание пользователя).
function runPickBody(into, opts) {
  const ladder = "ladder" in opts ? opts.ladder : modelLadder();
  // now с ключом это явный ответ вызывающего, и null тут значит «умолчание это
  // вердикт, строки не подсвечены». Поле без ключа подсвечивает строку подписки
  // по умолчанию.
  const now = "now" in opts ? opts.now : (ladder.find((m) => m.pin) || ladder[0] || null);
  const same = (m, pick) => m.model === pick.model && (m.harness || "") === (pick.harness || "");
  const keyOf = (m) => (m ? (m.model || "") + "\u0000" + (m.harness || "") : "");
  const autoMenu = Boolean(opts.auto);
  let auto = autoMenu;
  // autoPick это пара, которую работа получит без выбора человека: у задачи её
  // называет вердикт pick, у черновика сервер разрешает ярус подписки
  // по умолчанию тем же способом, что при запуске.
  let autoPick = now;
  let picked = null;
  let pickedByHand = false;
  let whyNote = null;
  let autoInput = null;
  const head = el("div", "hhead");
  head.append(el("span", "hph", "Модель"));
  if (autoMenu) {
    const sw = autoSwitch(true, (on) => setAuto(on));
    autoInput = sw.box;
    head.append(sw.wrap);
  }
  into.append(head);
  into.classList.toggle("is-auto", auto);
  // При пустой лестнице в меню видна причина отсутствия вариантов.
  if (!ladder.length) {
    into.append(el("span", "mwhy",
      opts.emptyNote || (harnessView && harnessView.note) || "подписок на машине нет"));
  }
  // Строка моделей не запускает работу, а называет подписку с моделью, которыми
  // она поедет. Запускают широкой половиной кнопки, и меню от выбора строки не
  // закрывается: дальше человек выбирает глубину.
  const rows = [];
  const pickOf = new Map();
  // Свёртка меню по подписке (DK-1570): первый уровень несёт строки подписок,
  // модели стоят внутри групп, и развёрнутая группа одна. Группа собирается по
  // имени из ответа ручки: у двух подписок одного вида две строки с квотами
  // каждой.
  const groups = [];
  const groupOf = new Map();
  const groupByModel = (m) => (m ? groupOf.get(m.harness || "") || null : null);
  // Ручной выбор помнится строкой: ушёл на другую подписку и вернулся, бегунок
  // стоит там, где его оставили, а не на вердикте (шкала v4).
  const hand = new Map();
  let curKey = keyOf(now);
  const slider = effSlider({
    verdict: opts.verdict || "",
    get: () => hand.get(curKey) || "",
    set: (lv) => {
      if (auto) return;
      if (lv) hand.set(curKey, lv);
      else hand.delete(curKey);
      if (opts.onEffort) opts.onEffort(lv);
    },
  });
  // Развёрнутая группа одна: клик по строке подписки раскрывает её модели и
  // сворачивает прежнюю, повторный клик по раскрытой сворачивает и её.
  const openGroup = (g) => {
    for (const x of groups) x.row.classList.toggle("open", x === g && Boolean(g));
  };
  // Меню открывается с развёрнутой группой текущей пары: вердиктной при
  // включённом переключателе, ручного выбора при выключенном. Точка у имени
  // группы называет, где эта пара стоит, а группа пары машины при включённом
  // переключателе остаётся яркой среди погашенных. До ответа ручки pick пара
  // машины неизвестна, и раскрывается группа умолчания без отметки выбора.
  const foldPaint = () => {
    const pair = (auto ? autoPick : picked) || autoPick;
    openGroup(groupByModel(pair || ladder.find((m) => m.pin) || ladder[0]));
    for (const g of groups) {
      const hold = Boolean(pair) && g.name === (pair.harness || "");
      g.row.classList.toggle("hold", hold);
      g.row.classList.toggle("verdgrp", auto && hold);
    }
  };
  // Подсвечена ровно одна строка: при включённом переключателе пара машины,
  // при выключенном выбор человека.
  const highlight = () => {
    const target = auto ? autoPick : picked;
    for (const r of rows) {
      const m = pickOf.get(r);
      r.classList.toggle("on", Boolean(target) && Boolean(m) && same(m, target));
    }
    foldPaint();
  };
  // Выбор строки пересобирает шкалу под её набор ступеней и возвращает бегунок
  // на её ручной выбор либо вердикт. Вызывающий узнаёт новый уровень тут же:
  // заказ запуска читает его по нажатию кнопки.
  const pickRow = (m, notify = true) => {
    picked = m;
    curKey = keyOf(m);
    slider.setLevels((m && m.levels) || []);
    if (notify && opts.onEffort) opts.onEffort(hand.get(curKey) || "");
  };
  // Переключение снимает ручную пару в обе стороны: включённая машина её не
  // принимает, а выключенная начинает выбор с чистого листа и держит шкалу
  // семьи пары машины.
  const setAuto = (on) => {
    auto = Boolean(on);
    if (autoInput) autoInput.checked = auto;
    into.classList.toggle("is-auto", auto);
    picked = null;
    pickedByHand = false;
    hand.clear();
    curKey = keyOf(autoPick);
    slider.setLevels((autoPick && autoPick.levels) || []);
    slider.repaint();
    highlight();
    if (opts.onModel) opts.onModel(null);
    if (opts.onEffort) opts.onEffort("");
  };
  // Начальный ручной выбор вызывающего ложится на открытую строку: разговор
  // помнит его между открытиями меню, и шкала обязана его показать.
  if (opts.getEffort) {
    const seed = opts.getEffort();
    if (seed) hand.set(keyOf(now), seed);
  }
  for (const m of ladder) {
    const gname = m.harness || "";
    let grp = groupOf.get(gname);
    if (!grp) {
      grp = { name: gname, row: modelGroupRow(gname), kids: el("div", "gkids") };
      groupOf.set(gname, grp);
      groups.push(grp);
      into.append(grp.row, grp.kids);
      grp.row.addEventListener("click", (ev) => {
        ev.stopPropagation();
        if (auto) return;
        openGroup(grp.row.classList.contains("open") ? null : grp);
      });
    }
    const row = modelMenuRow(m);
    pickOf.set(row, m);
    row.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (auto) return;
      pickedByHand = true;
      pickRow(m);
      highlight();
      if (opts.onModel) opts.onModel(m);
    });
    rows.push(row);
    grp.kids.append(row);
  }
  // Шкала открывается набором пары машины либо строки-умолчания: ступени
  // семьи обязаны стоять на экране до первого касания.
  // Восстановление шкалы из сохранённого выбора сохраняет его ревизию.
  pickRow(autoPick, !opts.getEffort);
  highlight();
  into.append(el("span", "hph gap", "Глубина размышления"));
  into.append(slider.root);
  // Полоса исхода записи (DK-1043): та же форма, что и остальное меню. Выбор
  // тут не запускает работу и не закрывает меню, он лишь называет исход, а
  // подпись широкой половины и сам запуск правит вызывающий код через
  // modeTell. Отдельного селекта рядом с кнопкой больше нет: два органа
  // управления на одно действие были отклонены приёмкой.
  const modeList = opts.modes || [];
  let mode = opts.mode || "";
  if (modeList.length) {
    into.append(el("span", "hph", "Что сделать с записью"));
    const bar = el("div", "tbar");
    const marks = [];
    for (const pair of modeList) {
      const btn = el("button", "tpick" + (pair[0] === mode ? " on" : ""), pair[1]);
      btn.type = "button";
      btn.addEventListener("click", (ev) => {
        ev.stopPropagation();
        mode = pair[0];
        opts.modeTell(pair[0]);
        for (const m of marks) m.classList.toggle("on", m === btn);
      });
      marks.push(btn);
      bar.append(btn);
    }
    into.append(bar);
  }
  return {
    // Вердикт приезжает ответом ручки pick целой парой: по ярусу и подписке
    // находится строка, которую машина поставит без выбора человека, а уровень
    // встаёт кольцом на шкалу.
    setVerdict(v) {
      const body = typeof v === "string" ? { effort: v } : (v || {});
      slider.setVerdict(body.effort || "");
      const via = opts.pinned || body.via || "";
      const row = now || (body.tier
        ? ladder.find((m) => (m.harness || "") === via &&
          (opts.pinned ? m.tier === body.tier
            : body.model ? m.model === body.model : m.tier === body.tier)) || null
        : null);
      if (whyNote) {
        whyNote.remove();
        whyNote = null;
      }
      if (!row) {
        // Причина отказа стоит в самом меню: включённый переключатель без пары
        // выглядел бы штатной работой, только погашенной.
        autoPick = null;
        if (!pickedByHand) picked = null;
        if (auto || !pickedByHand) {
          slider.setLevels([]);
          slider.repaint();
        }
        highlight();
        whyNote = el("span", "mwhy", body.note || "назначенная модель отсутствует в списке подписок; обновите страницу");
        into.append(whyNote);
        return null;
      }
      // Прикреплённая подписка строки Check сильнее вердикта: запуск едет ею,
      // и подсветка обязана стоять на ней. Вердикт тогда называет только
      // уровень.
      autoPick = row;
      // В ручном виде вердикт всё равно называет пару без выбора человека, и
      // точка группы обязана переехать на неё.
      if (!auto) {
        if (!autoMenu && !pickedByHand) {
          pickRow(autoPick, !opts.getEffort);
          highlight();
        } else foldPaint();
        return row;
      }
      curKey = keyOf(autoPick);
      slider.setLevels((autoPick && autoPick.levels) || []);
      slider.repaint();
      highlight();
      if (opts.onEffort) opts.onEffort("");
      return row;
    },
    setModel(pair) {
      if (picked && same(picked, pair)) return;
      const row = ladder.find((m) => same(m, pair)) || null;
      const effort = opts.getEffort?.();
      if (row && effort) hand.set(keyOf(row), effort);
      pickedByHand = true;
      pickRow(row, false);
      highlight();
    },
    pair() { return autoPick; },
    reason() { return whyNote ? whyNote.textContent : ""; },
    // Выбор модели и глубины жил один запуск (DK-1570): пуск возвращает меню к
    // паре машины, и подсветка выбора уходит вместе с ним.
    reset() {
      picked = null;
      pickedByHand = false;
      hand.clear();
      auto = autoMenu;
      if (autoInput) autoInput.checked = auto;
      into.classList.toggle("is-auto", auto);
      curKey = auto ? keyOf(autoPick) : "";
      slider.setLevels((autoPick && autoPick.levels) || []);
      slider.repaint();
      highlight();
      // Ручную пару держит вызывающий, и она тоже живёт один запуск. Без этого
      // следующая пачка разбора уехала бы ручным выбором при включённом
      // переключателе.
      if (auto) {
        if (opts.onModel) opts.onModel(null);
        if (opts.onEffort) opts.onEffort("");
      }
    },
  };
}
// Кольцо вердикта спрашивается открытием меню у обеих входов, поэтому чтение
// стоит одной функцией: вердикт зависит от строки задачи, и рисовать его заранее
// значило бы показать кольцо устаревшей правки. У цели вердикта на весь цикл
// нет, кольца там не будет.
function readPick(path, menu) {
  const request = (menu.request || 0) + 1;
  menu.request = request;
  const accept = (body) => menu.request === request ? menu.setVerdict(body) : null;
  return api(path)
    .then((r) => accept(r.ok ? (r.body || {})
      : { note: (r.body && (r.body.error || r.body.note)) || "назначение модели недоступно" }))
    .catch(() => accept({ note: "назначение модели недоступно: нет ответа сервера" }));
}

function armPickRing(project, id, menu) {
  return readPick("/api/projects/" + encodeURIComponent(project) + "/tasks/" +
    encodeURIComponent(id) + "/pick", menu);
}

function armDefaultPick(tier, menu) {
  return readPick("/api/harnesses/pick?tier=" + encodeURIComponent(tier), menu);
}

async function confirmDefaultPick(tier, menu) {
  const before = menu.pair();
  const next = await armDefaultPick(tier, menu);
  if (!next || (before && (before.harness !== next.harness || before.model !== next.model))) {
    sayResult(next
      ? "назначение изменилось: " + next.harness + " / " + next.model + "; проверьте модель и повторите запуск"
      : menu.reason() || "назначение модели недоступно", true);
    return false;
  }
  return true;
}

// run это способ поднять работу выбранной подпиской. По умолчанию это конвейер
// задачи, а груминг черновика поднимает себя сам: выбор подписки у него тот же,
// потому что разбор это такая же работа агента (замечание пользователя).
function runControl(project, id, make, label, isGoal, tip, afterOk, pinned, run, tiers, modes) {
  // isGoal тут остаётся ради подписи, а не ради запрета: выбор подписки у цели
  // такой же, как у задачи, и разводить их поведением больше незачем.
  const wide = make(label);
  if (tip) withTip(wide, tip);
  // Кнопка гаснет до ответа: пока запуск идёт, строка выглядит прежней, и
  // второе нажатие уходило вторым запуском, а возвращалось отказом «работа уже
  // идёт».
  // tiers это либо список ярусов, либо пара «список и выбранный по умолчанию»:
  // у запуска задачи умолчание это вердикт, у цели и разбора pro. Список больше
  // не рисуется полосой: строка меню модели называет ярус вместе с подпиской
  // (DK-1570), а умолчание подсвечивает строку лестницы. Поле auto включает
  // переключатель «Автоматически»: у формы задачи и у формы черновика он есть,
  // у цели вердикта нет и переключать нечего.
  const tierList = (tiers && tiers.list) || tiers || [];
  let tier = (tiers && tiers.now) || (tierList.includes(RUN_TIER) ? RUN_TIER : (tierList[0] || ""));
  // Строка лестницы, выбранная в меню: она называет подписку и ярус разом.
  // Пусто значит «как решит вердикт», и ярус тогда едет пустым полем: имени
  // такого яруса в раскладке нет, его называет сервер.
  let model = null;
  const tierOut = () => (model ? model.tier : (tier === TIER_VERDICT ? "" : tier));
  const harnessOut = () => (model ? model.harness : pinned);
  // Ручная глубина размышления: пусто едет вердиктом, выбор живёт один запуск.
  let effort = "";
  // modes это исход записи (DK-1043): список пар «значение, подпись меню»,
  // умолчание грумить. Кнопка сама переименовывает широкую половину по
  // ответу modes.verb, а run узнаёт исход третьим доводом, глубину четвёртым.
  const modeList = (modes && modes.list) || [];
  let mode = (modes && modes.now) || (modeList[0] && modeList[0][0]) || "";
  const modeOut = () => mode;
  const fixedTier = Boolean(tier) && tier !== TIER_VERDICT;
  const refreshPick = () => armDefaultPick(tier, menu);
  const fire = async (node) => {
    node.disabled = true;
    if (!model && fixedTier && !pinned && !(await confirmDefaultPick(tier, menu))) {
      node.disabled = false;
      return;
    }
    const harness = harnessOut();
    const said = tierOut();
    const depth = effort;
    // Модель и глубина выбраны на один запуск: следующее нажатие едет вердиктом
    // снова, а исход записи (mode) остаётся при строке как прежде.
    model = null;
    effort = "";
    if (menu) menu.reset();
    const going = run ? run(harness, said, modeOut(), depth)
      : startRun(project, id, harness, afterOk, said, depth);
    Promise.resolve(going).catch(console.error).finally(() => { node.disabled = false; });
  };
  wide.addEventListener("click", (ev) => {
    ev.stopPropagation();
    // Без выбора человека подписка едет пустой: её называет вердикт
    // запуска, и подстановка умолчания здесь закрыла бы ему дорогу.
    fire(wide);
  });
  // Стрелка стоит у кнопки всегда: ползунок глубины есть всякой работе, и
  // входа без выбора больше нет (DK-1570). Прикреплённая подписка строки Check
  // выбора не снимает, она правит умолчание: без выбора человека запуск едет
  // ею, и строка лестницы с ней же стоит подсвеченной.
  const grp = el("span", "split");
  grp.append(wide);
  const pop = el("div", "hpop");
  pop.hidden = true;
  // Список подписок стоит на общем учёте всплывашек: закрывают его те же три
  // пути, что и список кольца.
  let held = null;
  let menu = null;
  const shut = () => {
    pop.hidden = true;
    more.setAttribute("aria-expanded", "false");
    held = null;
  };
  menu = runPickBody(pop, {
    auto: Boolean(tiers && tiers.auto),
    now: pinned ? modelLadder().find((m) => m.tier === tier && m.harness === pinned) || null : null,
    pinned: pinned || "",
    onModel: (m) => { model = m; },
    getEffort: () => effort,
    onEffort: (lv) => { effort = lv; },
    modes: modeList,
    mode,
    modeTell: (value) => {
      mode = value;
      if (modes && modes.verb) wide.rename(modes.verb(value));
      if (modes && modes.tell) modes.tell(value);
    },
  });
  const more = el("button", wide.className + " more2");
  more.append(el("span", "car"));
  more.setAttribute("aria-label", "Выбрать модель и глубину");
  more.setAttribute("aria-expanded", "false");
  withTip(more, "Выбрать модель и глубину размышления запуска");
  more.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (!pop.hidden) {
      popupDrop(held);
      shut();
      return;
    }
    popupsShut(null);
    pop.hidden = false;
    more.setAttribute("aria-expanded", "true");
    held = popupHold(pop, shut);
    // Вверх список раскрывается там, где под кнопкой не хватает места: на
    // телефоне кнопка стоит низко, и раскрытый вниз список уезжает под нижние
    // вкладки. Считается это по месту кнопки на экране, а не по ширине окна:
    // низко она стоит и на ноутбуке, если доска прокручена до конца.
    if (!pop.hidden) {
      pop.classList.toggle("up", noRoomBelow(more));
      // Горизонталь считается числом: у списка, который шире места и слева от
      // кнопки, и справа, верной стороны нет вовсе.
      popFit(more, pop);
    }
    // Кольцо вердикта спрашивается открытием меню: вердикт зависит от строки
    // задачи, и стоять ему заранее значило бы показать кольцо устаревшей
    // правки. У цели вердикта на весь цикл нет, кольца там не будет.
    if (fixedTier && !pinned) refreshPick();
    else if (!isGoal && id && menu) armPickRing(project, id, menu);
  });
  if (fixedTier && !pinned) refreshPick();
  grp.append(more, pop);
  return wireDisabled(grp, wide, more);
}

// Составная кнопка возвращается наружу узлом span, а не голым button, и у
// span своего disabled нет: без этого свойства форма черновика (formPage,
// DK-1043) не могла бы гасить сборную кнопку тем же полем, каким гасит
// плоскую. Свойство правит обе половины разом: широкую и стрелку меню.
function wireDisabled(container, wide, opener) {
  Object.defineProperty(container, "disabled", {
    get() { return wide.disabled; },
    set(v) {
      wide.disabled = v;
      if (opener) opener.disabled = v;
    },
    configurable: true,
  });
  return container;
}

// Хватает ли под узлом места на раскрытый список. Мерить нечем (стенд, старый
// браузер), значит раскрываем вниз, как было: догадка тут хуже прежнего
// поведения.
function noRoomBelow(node) {
  if (!node.getBoundingClientRect || !window.innerHeight) return false;
  const box = node.getBoundingClientRect();
  if (!box || !box.bottom) return false;
  return box.bottom + HPOP_ROOM > window.innerHeight;
}

// Сколько места просит раскрытый список: две шапки, строки подписок в одну
// полосу и полоса ярусов. Точная высота известна только после вставки, а
// решение о стороне принимается до неё, поэтому тут запас по макету.
const HPOP_ROOM = 200;

// Прокручиваемые предки и панель обрезают меню даже внутри окна браузера.
// Границы берутся по каждой оси отдельно, без рамки и полосы прокрутки.
function popBounds(pop) {
  const bounds = { left: screenLeft(), right: screenRight(), top: 0, bottom: window.innerHeight || 0 };
  if (!window.getComputedStyle) return bounds;
  for (let at = pop.parentNode; at; at = at.parentNode) {
    if (at.nodeType !== 1 || !at.getBoundingClientRect) continue;
    const style = window.getComputedStyle(at);
    const rect = at.getBoundingClientRect();
    const clips = (value) => /^(auto|scroll|hidden|clip|overlay)$/.test(value);
    if (clips(style.overflowX) && at.clientWidth > 0) {
      const left = rect.left + at.clientLeft;
      bounds.left = Math.max(bounds.left, left);
      bounds.right = Math.min(bounds.right, left + at.clientWidth);
    }
    if (clips(style.overflowY) && at.clientHeight > 0) {
      const top = rect.top + at.clientTop;
      bounds.top = Math.max(bounds.top, top);
      bounds.bottom = Math.min(bounds.bottom, top + at.clientHeight);
    }
  }
  return bounds;
}

// Горизонталь раскрытого списка. Место ему называется числом, а не выбором
// стороны: сторона отвечала на вопрос «влево от кнопки или вправо», а у
// телефона верного ответа среди двух нет вовсе, потому что список шире свободного
// места с обеих сторон. Тут список ставится туда, где висел бы всегда (правым
// краем на кнопке), а потом задвигается в границы главной части экрана.
//
// Ширина спрашивается у самого списка, а не берётся из стилей: на телефоне она
// своя, и второе объявление её в коде разошлось бы с первым молча. Мерить
// нечем (стенд, старый браузер), значит список остаётся там, куда его поставил
// стиль: догадка тут хуже.
function popFit(node, pop) {
  if (!pop || !pop.style) return;
  pop.style.left = "";
  pop.style.right = "";
  if (!node.getBoundingClientRect || !pop.getBoundingClientRect) return;
  const host = pop.parentNode && pop.parentNode.getBoundingClientRect
    ? pop.parentNode.getBoundingClientRect() : null;
  const box = node.getBoundingClientRect();
  const bounds = popBounds(pop);
  pop.style.maxWidth = Math.max(0, bounds.right - bounds.left - 2 * HPOP_EDGE) + "px";
  const list = pop.getBoundingClientRect();
  const width = (list && list.width) || 0;
  if (!host || !box || !width) return;
  const edgeL = bounds.left + HPOP_EDGE;
  const edgeR = bounds.right - HPOP_EDGE;
  let want = box.right - width;
  if (want + width > edgeR) want = edgeR - width;
  if (want < edgeL) want = edgeL;
  pop.style.left = Math.round(want - host.left) + "px";
  // Правый край снимается вместе с постановкой левого: в стилях список висит
  // на правом крае кнопки, и оба края разом растянули бы его во всю ширину.
  pop.style.right = "auto";
  const height = window.innerHeight;
  if (!height || !Number.isFinite(box.top) || !Number.isFinite(box.bottom)) return;
  const gap = 6;
  const above = Math.max(0, box.top - bounds.top - HPOP_EDGE - gap);
  const below = Math.max(0, bounds.bottom - box.bottom - HPOP_EDGE - gap);
  const up = below < (pop.scrollHeight || list.height) && above > below;
  pop.style.maxHeight = Math.floor(up ? above : below) + "px";
  pop.style.top = up ? "auto" : Math.round(box.bottom - host.top + gap) + "px";
  pop.style.bottom = up ? Math.round(host.bottom - box.top + gap) + "px" : "auto";
}

// Правый край места: у главной части экрана он совпадает с краем окна, и
// мерить надо именно окно, а не документ, который бывает шире от прокрутки.
function screenRight() {
  const doc = document.documentElement;
  return (doc && doc.clientWidth) || window.innerWidth || 0;
}

// Левый край места, отведённого всплывашке: режет её главная часть экрана, а
// не окно, и мерить надо её. Нечем мерить, значит краем считается край окна.
function screenLeft() {
  const box = document.getElementById("groups");
  const rect = box && box.getBoundingClientRect ? box.getBoundingClientRect() : null;
  return (rect && rect.left) || 0;
}

// Зазор от края: список, прижатый вплотную к границе, читается как обрезанный.
const HPOP_EDGE = 8;

// Пункт меню строки: та же кнопка, что и в меню плюса, только со своим
// действием. Кнопкой, а не подписью, потому что жмут её и пальцем, и с
// клавиатуры, и читалка экрана обязана назвать её кнопкой.
function menuRow(label, tip, go) {
  const opt = el("button", "pmrow", label);
  opt.type = "button";
  if (tip) withTip(opt, tip);
  opt.addEventListener("click", (ev) => {
    ev.stopPropagation();
    go(opt);
  });
  return opt;
}

// Стоит ли за строкой признак работы, любой. Работа за ней идёт, шла нашей
// сессией или кончилась вместе с ней, и во всех трёх случаях разговор у задачи
// уже есть. От этого зависит главная кнопка строки. Есть признак, значит кнопка
// продолжает работу в том же разговоре; нет признака, значит она запускает
// новую, и это самое частое действие очереди (решение пользователя).
//
// Слово talk этой функции больше не принадлежит. Оно осталось за живым
// разговором без работы (rowTalkLive и всё, что от неё), и пара понятий тут
// путалась три приёмки подряд: одно про признак работы, другое про идущий ход
// в чате (замечание ревью 12).
function rowHasRun(row) {
  return Boolean(row && row.run);
}

// Действие прямо со строки: поднять конвейер, снять живую сессию или зайти в
// разговор, не открывая задачу. Ручки те же, что у экрана задачи (POST и DELETE
// runs), и ответ выходит в ту же строку результата.
//
// Место кнопки не зависит ни от чего: слева кнопка работы, справа кнопка
// разговора, дальше три точки. Прежде главную кнопку выбирало состояние строки
// (есть за ней запись работы, значит чат, нет, значит запуск), и в одной секции
// In progress у одних строк стоял чат, у других запуск: «логика главной кнопки
// непонятна» (замечание пользователя). Признак этот к тому же невидим, запись
// работы на строке ничем не подписана, и угадать по строке, что даст нажатие,
// было нельзя.
//
// Кнопка работы отвечает за одно: двинуть задачу дальше. Что именно она
// сделает, видно по ней самой, а не по скрытому признаку:
//   красный «Стоп», когда работа идёт нашей tmux-сессией;
//   жёлтый пуск с подписью секции («Выполнить», «Продолжить», «Проверить и
//   закрыть») во всех прочих случаях.
// Разговор за строкой уже есть, значит пуск не заводит второго исполнителя, а
// поднимает ход в том же разговоре: сервер разбудит живую сессию или поднимет
// резюм (жалоба на DK-460). Разговора нет, значит пуск заказывает работу
// конвейером, и подписку с уровнем модели для неё выбирают под тремя точками.
//
// Кнопка разговора стоит у всякой строки, чем бы та ни была занята: чат к
// конвейеру не привязан, и правило от этого объясняется одной фразой, «чат есть
// у каждой задачи». Прежде она то стояла главной, то пряталась в меню, и один и
// тот же пункт «Чат по задаче» открывал ровно тот же разговор, что и кнопка.

// Идёт ли по строке ход прямо сейчас. Ход идёт и тогда, когда агент стоит с
// вопросом к человеку: сессия жива, ответ двинет её дальше, и снимать её
// человеку есть за что.
function rowOnRun(row) {
  return Boolean(row && (row.run_busy || (row.waiting && row.waiting.state)));
}

// Работа идёт нашей tmux-сессией, и снять её есть чем: только у такой строки
// кнопка работы это красный «Стоп», во всех прочих случаях там жёлтый пуск с
// подписью действия секции. Правило одно на строку доски и на полосу действий
// задачи, и живёт оно тут, а не двумя списками условий в двух местах.
//
// Разошлись эти два места на живом случае DK-543: на форме задачи кнопку
// выбирало существование tmux-сессии, и у простаивающего разговора (сессия
// жива, последняя реплика была две минуты назад) стоял «Стоп», хотя снимать
// было нечего, а строке нужен был пуск (замечание пользователя).
function rowOurRun(row) {
  return Boolean(row) && (row.run === "tmux" || row.run === "chat") && rowOnRun(row);
}

// Что строка предлагает человеку. Ответов пять, и правило одно на список доски
// и на полосу действий формы задачи:
//   stop   работа наша и идёт, её снимают;
//   busy   ход идёт в чужой сессии, снимать нечем и продолжать некуда;
//   resume за строкой есть признак работы, и продолжение идёт в её разговор;
//   held   строку держит маркер «после DK-NNN», конвейеру её брать рано;
//   start  работы за строкой нет, идёт обычный запуск.
//
// Правило вынесено сюда после третьей приёмки DK-716. Форма задачи держала
// свой список условий и на секции In progress отдавала пустую полосу. Расчёт
// был на кнопку продолжения в панели разговора, а до неё от пустого места ни
// подсказки, ни намёка. В списке при тех же данных кнопка стояла, и человек
// читал два экрана одной задачи как два разных ответа.
//
// Секция строки в правило не входит. Ответ считается по признакам работы, а
// подпись действия секция даёт отдельно, через actionLabel. Параметр секции тут
// стоял и не читался, а два экрана называют её по-разному: список ключом
// секции, форма полем строки (замечание ревью 12).
function rowActionKind(row) {
  if (rowOurRun(row)) return "stop";
  if (row && row.run_busy) return "busy";
  if (rowHasRun(row)) return "resume";
  if (row && row.held_by && row.held_by.length) return "held";
  return "start";
}

// Подсказки кнопки работы. Текст один на оба экрана по той же причине, по
// какой одно правило. Обещать человеку разное про одну кнопку нельзя.
function busyTip(label) {
  return label + ": по строке идёт ход, и вводная продолжения уехала бы в живую "
    + "сессию посреди него. Сессия эта не наша, и снять её отсюда нечем.";
}

function resumeTip(label) {
  return label + ": сервер поднимет ход в том же разговоре, разбудив живую "
    + "сессию или подняв резюм. Второго исполнителя конвейером тут не заводят.";
}

// Что сделает «Стоп» у этой строки. Работу конвейера снимают целиком: сессия у
// него служебная, возобновление это новый запуск, и состояние он прочтёт с
// диска. Работу, идущую в окне разговора, так снимать нельзя, у неё память
// человека: там прерывают ход, кладут конец работы в реестр и оставляют
// разговор жить (DK-716). Кнопка обязана говорить это до нажатия: два разных
// исхода под одним значком человек различает только подсказкой.
function stopTip(row) {
  // Стоп уже нажат и дожимается: ход прерван, а субагенты, которым агент раздал
  // работу фоном, дописывают своё. Кнопка тут остаётся на месте нарочно, работа
  // ведь идёт, и подсказка обязана сказать, что второго нажатия не нужно.
  if (row && row.run_stopping) {
    return "Стоп нажат: ход прерван, а фоновые субагенты ещё дорабатывают. "
      + "Всякий их ход прервётся тем же стопом, и работа по задаче снимется, когда они встанут.";
  }
  if (row && row.run === "chat") {
    return "Стоп: текущий ход агента прервётся, работа по задаче снимется, "
      + "а разговор останется жить и следующую реплику возьмёт.";
  }
  return "Стоп: " + STOP_TIP;
}

// Выбор рабочей сессии для стопа. По строке работает не одна, и сервер вместо
// остановки первой попавшейся отвечает списком: какая из них «та самая», знает
// только человек, а прерванный чужой ход стоит потерянной работы. Всплывашка
// та же, что у выбора подписки, и закрывается она теми же тремя путями.
function stopPickShow(box, btn, project, row, r) {
  const list = (r && r.body && Array.isArray(r.body.sessions)) ? r.body.sessions : [];
  if (!r || r.ok || list.length < 2) return;
  // Прошлый выбор снимается: второе нажатие иначе вешало бы вторую всплывашку
  // поверх первой.
  for (const gone of (box.children || []).slice()) {
    if (String(gone.className || "").includes("spick")) gone.remove();
  }
  const menu = el("div", "pmenu rmenu spick");
  let held = null;
  const shut = () => { menu.hidden = true; held = null; menu.remove(); };
  for (const one of list) {
    const when = one.moved ? whenAgo({ at: new Date(one.moved * 1000), exact: true }, Date.now()) : "";
    const what = one.live === "waiting" ? "ждёт ответа" : "идёт ход";
    const label = one.tmux || one.session;
    menu.append(menuRow(label, [one.title, what, when].filter(Boolean).join(", "), () => {
      popupDrop(held);
      shut();
      btn.disabled = true;
      stopRun(project, row.id, one.session)
        .catch(console.error).finally(() => { btn.disabled = false; });
    }));
  }
  box.append(menu);
  popupsShut(null);
  menu.classList.toggle("up", noRoomBelow(btn));
  held = popupHold(menu, shut);
  sayResult(r.body.error || "", false);
}

function rowAction(project, row, sect) {
  const grp = el("span", "racts");
  // Работа наша и идёт нашей tmux-сессией: её снимают со строки. Спрашивается
  // это общим правилом (rowActionKind): полоса действий задачи выбирает кнопку
  // тем же вопросом, и разойтись им теперь негде.
  const kind = rowActionKind(row);
  const ours = kind === "stop";
  // Ход идёт, но сессия не наша: снимать нечего, а продолжение уехало бы в
  // живой ход посторонней сессии. Кнопка тут стоит погашенной с причиной.
  const busy = kind === "busy";
  const resumes = kind === "resume";
  // Выбор подписки и уровня собирается до кнопки: лежит он под тремя точками,
  // а само нажатие на кнопку запуска идёт умолчанием.
  let pick = null;
  // Причина, по которой у строки выбирать нечего. Три точки стоят у всякой
  // строки, и погашенные они обязаны сказать, почему погашены: молчащая кнопка
  // неотличима от сломанной.
  let pickWhy = "";
  // Закрывалка меню объявлена раньше самого меню: зовёт её и строка подписки
  // внутри него, а собирается меню последним, когда известен весь состав.
  let shutMenu = () => {};
  // Кольцо вердикта для меню строки спрашивается его открытием: ставит его
  // тот, кто меню собрал, а пустая заглушка стоит у строк без меню.
  let rowPickMenu = () => {};
  let main;
  if (ours) {
    main = el("button", "btn btn-sm btn-danger btn-ico rstop");
    main.append(icon("i-stop"));
    main.setAttribute("aria-label", "Стоп");
    withTip(main, stopTip(row));
    pickWhy = "по строке идёт ход нашей сессией, и подписку ему на ходу не сменить";
    main.addEventListener("click", (ev) => {
      ev.stopPropagation();
      // Кнопка гаснет до ответа: пока стоп идёт, строка выглядит прежней, и
      // второе нажатие уходило вторым запросом.
      main.disabled = true;
      stopRun(project, row.id)
        .then((r) => { stopPickShow(grp, main, project, row, r); })
        .catch(console.error).finally(() => { main.disabled = false; });
    });
  } else if (busy) {
    const label = actionLabel(sect);
    main = el("button", "btn btn-sm btn-ico rmain");
    main.append(icon("i-play"));
    main.disabled = true;
    main.setAttribute("aria-label", label);
    withTip(main, busyTip(label));
    pickWhy = "по строке идёт чужой ход";
  } else if (resumes) {
    const label = actionLabel(sect);
    main = el("button", "btn btn-sm btn-acc btn-ico rmain");
    main.append(icon("i-play"));
    main.setAttribute("aria-label", label);
    withTip(main, resumeTip(label));
    pickWhy = "продолжение идёт в том же разговоре, и подписку ему выбрал первый заход";
    main.addEventListener("click", (ev) => {
      ev.stopPropagation();
      main.disabled = true;
      continueTask(project, row.id).catch(console.error).finally(() => { main.disabled = false; });
    });
  } else {
    const label = actionLabel(sect);
    if (row.held_by && row.held_by.length) {
      // Задачу с неснятым ребром конвейер брать не должен, и кнопка говорит
      // это сама: погашенная с причиной понятнее исчезнувшей. Держит строку
      // held_by, а не маркер after: ребро снимает уже слияние предпосылки.
      main = el("button", "btn btn-sm btn-ico rmain");
      main.append(icon("i-play"));
      main.disabled = true;
      main.setAttribute("aria-label", label);
      withTip(main, label + ": сначала " + row.held_by.join(", "));
      pickWhy = "сначала " + row.held_by.join(", ");
    } else {
      // Строка списка остаётся на доске и после нажатия (DK-316): экран не
      // уезжает из-под пальца, и afterOk тут не передаётся. Заказ дословно всё
      // равно виден по наведению.
      const pin = checkPin(Object.assign({ sect: sect }, row));
      const goal = /^Цель:/.test(row.title);
      const hint = pin ? checkTip(Object.assign({ sect: sect }, row))
        : orderHint(row.order, row.accept, sect, row.id, goal);
      // Уровень модели выбирается там же, где глубина. У задачи по умолчанию
      // стоит вердикт: назначает исполнителя и ярус agentctl pick, а не глаз
      // диспетчера, и человек его лишь переопределяет. У цели вердикта на весь
      // цикл нет, там умолчание pro.
      let tier = goal ? RUN_TIER : TIER_VERDICT;
      // Строка лестницы из меню называет подписку и ярус разом; без неё ярус
      // едет пустым полем, и его называет сервер.
      let model = null;
      const tierOut = () => (model ? model.tier : (tier === TIER_VERDICT ? "" : tier));
      const harnessOut = () => (model ? model.harness : pin);
      // Ручная глубина живёт один запуск, пустое поле едет вердиктом.
      let effort = "";
      main = el("button", "btn btn-sm btn-acc btn-ico rmain");
      main.append(icon("i-play"));
      main.setAttribute("aria-label", label);
      // Дорога к выбору названа тут же: сам запуск идёт умолчанием, а модель
      // с глубиной выбирают под тремя точками рядом.
      withTip(main, [label + ".", hint,
        "Модель и глубину размышления выбирают под тремя точками.", talkWarn(row)]
        .filter(Boolean).join(" "));
      const fire = async () => {
        main.disabled = true;
        if (!model && goal && !pin && !(await confirmDefaultPick(tier, menu))) {
          main.disabled = false;
          return;
        }
        const harness = harnessOut();
        const depth = effort;
        const said = tierOut();
        // Выбор действовал на этот запуск: следующий уходит вердиктом снова.
        model = null;
        effort = "";
        if (menu) menu.reset();
        startRun(project, row.id, harness, "", said, depth, mixedCheckIntent(sect, row.accept))
          .catch(console.error).finally(() => { main.disabled = false; });
      };
      main.addEventListener("click", (ev) => {
        ev.stopPropagation();
        // Пустая подписка без выбора человека: её решает вердикт запуска.
        fire();
      });
      // Меню строки то же, что у кнопки пуска: строки моделей и ползунок
      // глубины есть всякому запуску, и вырожденного входа больше нет (DK-1570).
      const box = el("span", "rpick");
      let menu = null;
      menu = runPickBody(box, {
        // У цели вердикта нет, и автоматического выбора там не бывает: ярус
        // витка задан самим циклом.
        auto: !goal,
        // Подсветка называет запуск по умолчанию: у Check это пара прикреплённой
        // подписки на рабочем ярусе, у очереди вердикт, и строка не подсвечена.
        now: pin ? (modelLadder().find((m) => m.harness === pin && m.tier === RUN_TIER) ||
          modelLadder().find((m) => m.harness === pin) || null) : null,
        pinned: pin,
        onModel: (m) => { model = m; },
        getEffort: () => effort,
        onEffort: (lv) => { effort = lv; },
      });
      rowPickMenu = () => {
        if (goal && !pin) armDefaultPick(tier, menu);
        else if (!goal && menu) armPickRing(project, row.id, menu);
      };
      pick = box;
    }
  }
  grp.append(main);
  grp.append(rowChatBtn(project, row));
  // Три точки стоят у всякой строки третьей кнопкой. Прошлый заход снял их
  // вовсе, а выбор подписки увёл под правую кнопку мыши и долгое нажатие:
  // «выбор подписки правой кнопкой плохое решение, ты даже не видишь, что
  // такой функционал есть, можешь только догадаться, плюс в мобильном виде это
  // вообще не работает» (замечание пользователя). Обещает выбор теперь сама
  // кнопка, а правая кнопка мыши осталась вторым входом для тех, кто к ней
  // привык.
  //
  // Стоят они и там, где выбирать нечего, только погашенными: прежде их ставил
  // состав меню, и у одной строки точки были, а у соседней нет (замечание
  // пользователя). Причина, по которой кнопка погашена, лежит в её подсказке
  // ровно так же, как у погашенного запуска.
  const dots = el("button", "btn btn-sm btn-ico rdots");
  dots.append(icon("i-dots"));
  dots.setAttribute("aria-label", "Модель и глубина размышления");
  grp.append(dots);
  if (!pick) {
    dots.disabled = true;
    withTip(dots, "Модель и глубина размышления: " + (pickWhy || "выбирать нечего"));
    return grp;
  }
  let held = null;
  // Меню строки закрывается теми же тремя путями, что и остальные всплывашки
  // дашборда: повторным нажатием по своей кнопке, кликом мимо и Escape.
  const menu = el("div", "pmenu rmenu");
  menu.hidden = true;
  menu.append(pick);
  shutMenu = () => {
    menu.hidden = true;
    dots.setAttribute("aria-expanded", "false");
    held = null;
  };
  dots.setAttribute("aria-expanded", "false");
  withTip(dots, "Модель и глубина размышления для запуска");
  const openPick = () => {
    if (!menu.hidden) {
      popupDrop(held);
      shutMenu();
      return;
    }
    // Соседняя всплывашка уходит с открытием этой: два раскрытых списка разом
    // экран не показывает ни в одном месте дашборда.
    popupsShut(null);
    menu.hidden = false;
    dots.setAttribute("aria-expanded", "true");
    held = popupHold(menu, shutMenu);
    // Вверх меню раскрывается там, где под кнопкой не хватает места: строка
    // стоит низко, и раскрытое вниз оно уезжает под нижние вкладки.
    menu.classList.toggle("up", noRoomBelow(dots));
    rowPickMenu();
  };
  dots.addEventListener("click", (ev) => {
    ev.stopPropagation();
    openPick();
  });
  // Правая кнопка мыши на самом запуске: второй вход к тому же выбору. Сам по
  // себе он не виден, и единственным входом ему быть нельзя, а рядом с
  // видимыми тремя точками он никому не мешает.
  main.addEventListener("contextmenu", (ev) => {
    if (ev.preventDefault) ev.preventDefault();
    if (ev.stopPropagation) ev.stopPropagation();
    openPick();
  });
  grp.append(menu);
  return grp;
}

// opts.quiet это тихая подача строки, ждущей чужой задачи: она стоит в Blocked
// нижним ярусом и не должна спорить с парковками, у которых человека и правда
// ждут.
function renderRow(project, row, sect, opts) {
  const quiet = Boolean(opts && opts.quiet);
  const tr = freshMark(el("tr", "trow" + (quiet ? " rwait" : "")), row.id);
  // Кружок состояния живёт внутри ячейки номера, а не отдельной колонкой: у
  // колонки была бы своя подпись в шапке, а сказать о ней нечего, кружок и так
  // читается рядом с номером.
  const idc = el("td", "id");
  const dot = rowDot(project, row);
  if (dot) idc.append(dot);
  const num = el("span", "", row.id);
  // Приёмка и пометки строки Check («код слит», «без выката») приходят
  // подсказкой номера, когда записи этапа у строки нет вовсе: колонка хода
  // сказала бы их сама, но у пустой колонки узла нет, и след слитого кода
  // пропадал из списка совсем (замечание 6 ревью).
  const note = row.stage ? "" : stageNote(row);
  idc.append(note ? withTip(num, note) : num);
  tr.append(idc);
  const { cell: ttc, box: tt } = tblCell("tt");
  tt.append(withFull(el("span", "ttl", row.title), row.title));
  // Копия колонки хода для узкого экрана: тот же виджет второй раз, внутри
  // заголовка (DK-1119, ход по замечанию ревью). Заголовок и так стоит
  // второй строкой на телефоне, и колонка хода ложится в неё же следующей
  // строчкой текста, а не заводит для себя третью строку раскладки (ранее
  // стоявшую grid-row:3, ту же регрессию, которую раньше правило решение
  // «Две строки, а не три»). На ноутбуке копия скрыта стилем, там ход стоит
  // отдельной ячейкой между заголовком и рангом.
  // Копия стоит раньше чипов: на телефоне ход и чипы идут одной строчкой, ход
  // впереди, чипы за лентой (вариант 3b макета, замечание 7 ревью).
  const stageNarrow = stageColumn(row, true);
  if (stageNarrow) {
    const wrap = el("span", "stage-narrow");
    wrap.append(stageNarrow);
    tt.append(wrap);
  }
  // Чипы лежат своей коробкой, а не россыпью рядом с заголовком: на телефоне
  // они уходят под него отдельной строкой, и заголовку достаётся вся ширина.
  // Рядом с заголовком они ширины не отдавали, и от длинного названия
  // оставался столбик обрубков.
  const chips = rowChips(project, row);
  if (chips.length) {
    const box = el("span", "rchips");
    for (const chip of chips) box.append(chip);
    tt.append(box);
  }
  tr.append(ttc);
  // Колонка хода между заголовком и рангом (DK-1119, макет 2a): пустая
  // ячейка у строки без записи этапа, сетку колонки это не ломает. На
  // телефоне сама ячейка скрыта, копия хода стоит внутри заголовка выше.
  const stagec = el("td", "stage");
  const stageBox = stageColumn(row);
  if (stageBox) stagec.append(stageBox);
  tr.append(stagec);
  // Ранг и дата стоят своими колонками, а не приписками в хвосте: по ним
  // сортирует шапка, и колонка, которой нет в таблице, подписи в шапке не
  // соответствует ничем.
  tr.append(rankCell(row, "td"));
  // Дата последней правки вместо возраста днями: считает её taskctl по git
  // blame, клиент только показывает. Слова «правка» рядом с датой нет,
  // объяснение пришло подсказкой по наведению.
  const when = el("td", "twhen");
  if (row.moved) {
    when.append(withTip(el("span", "stale dashed", whenShort(row.moved)),
      whenTip(row.moved)));
  }
  tr.append(when);
  const { cell: metac, box: meta } = tblCell("meta");
  meta.append(rowAction(project, row, sect));
  tr.append(metac);
  tr.addEventListener("click", () => {
    // После броска строки браузер шлёт клик тем же нажатием: перетаскивание не
    // уводит внутрь задачи.
    if (dragAteClick()) return;
    goKeepingChat(project + "/" + row.id);
  });
  // Двигается перетаскиванием только очередь: в остальных секциях порядок
  // ручной и от ранга не зависит, там жест обещал бы то, чего не делает.
  // Перетаскивание живёт в самой очереди: ждущая задач строка нарисована в
  // Blocked, и жест там обещал бы место в списке, которого она не занимает.
  // Своим порядком очередь стоит только тогда, когда её не переставила шапка:
  // в списке по чужой колонке место строки ничего не обещает, и жест двигал бы
  // ценность вслепую.
  if (sect === "backlog" && !quiet && !tblSort("tasks").col) wireDrag(project, tr, row);
  return tr;
}

// Отпечаток строки доски: всё, из чего она нарисована, вместе с секцией, от
// которой идёт подпись кнопки. Живая работа в отпечаток входит сама, полем
// строки. У строки, где не изменилось ничего, узел переживает обновление
// нетронутым вместе с фокусом на кнопке.
function rowSign(row, sect) {
  return JSON.stringify(row) + "|" + sect + "|" + harnessSign() +
    (freshRow === row.id ? "|fresh" : "") + "|" + tblHeadSign("tasks");
}

// Только что заведённая строка. Заводят её с формы, а ищут потом глазами среди
// соседей, и пометка отвечает на вопрос «где она»: у доски строка стоит по
// рангу, у накопителя по времени, и в обоих списках новая запись оказывается не
// там, куда смотрит человек (замечание пользователя). Метка одноразовая: её
// снимает та же отрисовка, что её показала, и следующая перерисовка списка
// оставляет строку обычной.
let freshRow = "";

function freshMark(node, id) {
  if (!id || id !== freshRow) return node;
  node.classList.add("fresh");
  freshRow = "";
  return node;
}

// Отпечаток списка подписок: им нарисована кнопка запуска, и строка, не
// знающая про смену списка, держала бы стрелку выбора там, где выбирать уже
// нечего, до самой перезагрузки страницы.
function harnessSign() {
  return harnesses().map((h) => h.name).join(",") + "|" + ((harnessView && harnessView.note) || "");
}

// Половин у доски больше нет: сессии уехали в свой таб, и телефон показывает
// все четыре раздела подряд, как их показывает ноутбук. Прежде In progress с
// Check прятались за переключателем половин, и он отвечал на тот же вопрос,
// что и полоса табов над ним (решение пользователя).

// Заведение задачи на телефоне это плавающий плюс над нижними вкладками:
// полоса кнопок съедала полэкрана ещё до первой строки доски.
function newTaskFab(project) {
  const btn = el("button", "fab", "+");
  btn.type = "button";
  btn.title = "Завести в " + project;
  btn.setAttribute("aria-label", "Завести в " + project);
  // Тот же выбор, что у кнопки на ноутбуке: меню раскрывается над плюсом, а не
  // уводит на экран. На телефоне это и есть главная дорога к заведению.
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    makeMenuAt(btn, project);
  });
  return btn;
}

// Blocked собран из двух ярусов: сверху настоящие парковки с причиной, их
// подача прежняя, ниже строки, ждущие чужой задачи. Непустой ярус подписан
// всегда, даже когда он в секции один: без подписи тихая строка читалась бы
// припаркованной, а семь строк под словом Blocked не говорят, чего ждут.
// Порядок внутри яруса прежний, по рангу с доски.
function blockedItems(project, parked, held) {
  const items = [];
  const tier = (label, list, quiet) => {
    if (!list.length) return;
    items.push({
      key: "tier-" + (quiet ? "tasks" : "human"),
      sign: label + "|" + list.length,
      make: () => {
        const band = tblBand("tasks", "btier-band");
        const head = el("div", "btier" + (quiet ? " quiet" : ""), label);
        head.append(el("span", "n", String(list.length)));
        band.cell.append(head);
        return band.tr;
      },
    });
    for (const row of list) {
      items.push({
        key: row.id,
        // Секция строки в отпечатке своя: ярус решает и подпись кнопки, и
        // тишину строки, и без него переехавшая строка не перерисовалась бы.
        sign: rowSign(row, quiet ? "blocked-wait" : "blocked"),
        // Ждущая задач строка остаётся строкой очереди: кнопка у неё та же
        // погашенная «Выполнить» с причиной, а не «заблокирована».
        make: () => renderRow(project, row, quiet ? "backlog" : "blocked", { quiet: quiet }),
      });
    }
  };
  tier("ждут человека", parked, false);
  tier("ждут задач", held, true);
  return items;
}

// Экран доски открывается одним из двух: задачами или накопителем черновиков.
// Своего раздела в меню у черновиков больше нет: они лежат на той же доске, и
// разделом стояли наравне с «Агентами», у которых обзор всех проектов сразу
// (решение пользователя). Старый адрес #проект/drafts никуда не делся, он
// открывает второй таб.
// Узкий экран это телефон: там колонки нет, разделы живут нижними вкладками, и
// доска раскладывается по табам целиком.
function narrowScreen() {
  return Boolean(window.matchMedia && window.matchMedia("(max-width:900px)").matches);
}

// phoneScreen это более узкая граница, чем narrowScreen: тот же порог, что у
// сжатой полосы чипов чата в style.css (DK-879). На такой ширине заголовок и
// полоса обязаны уместиться в две строки экрана, и чипов задач в строке видно
// меньше, чем на планшете и на столе.
function phoneScreen() {
  return Boolean(window.matchMedia && window.matchMedia("(max-width:520px)").matches);
}

// Табы экрана доски: задачи, сессии проекта, накопитель черновиков и список
// LLD. Четыре их на любой ширине. Раздела «Агенты» с обзором всех досок сразу
// больше нет: сессии это работа проекта, и место им на его доске, а сквозной
// обзор машины живёт общим списком разговоров в панели (решение пользователя).
// Список LLD переехал туда же: решения по docs/lld это раздел проекта, а
// группа «Разделы» в колонке держала из трёх строк одну рабочую (DK-1456).
// У каждого таба свой адрес: таб переживает обновление, кнопку «назад» и
// ссылку.
function boardKinds() {
  return [["tasks", "Задачи"], ["sess", "Сессии"], ["drafts", "Черновики"],
    ["lld", "LLD"]];
}

// Адрес таба: у задач это сама доска, у остальных её хвост.
function boardKindHash(project, key) {
  if (key === "drafts") return project + "/drafts";
  if (key === "sess") return project + "/sess";
  if (key === "lld") return project + "/lld";
  return project;
}

function boardKindNow(kind) {
  return kind === "drafts" || kind === "sess" || kind === "lld"
    ? kind : "tasks";
}

// Числа на табах доски: задачи считает доска, сессии список работ, черновики
// сервер чтением накопителя. Держатся они одним местом, потому что показать их
// надо на любом из четырёх экранов, а знает каждый экран только своё. У LLD
// числа нет вовсе: счётчик документов ни к какому действию не ведёт, а полоса
// табов на телефоне и так впритык.
let shownCounts = { tasks: 0, sess: 0, drafts: 0 };

function countsSet(part) {
  shownCounts = Object.assign({}, shownCounts, part || {});
}

// Табличный вид трёх разделов доски (POC DK-397). Задачи, сессии и накопитель
// это три списка об одном и том же, и выглядели они по-разному: у накопителя
// над списком стояло слово «Черновики» с числом, повторявшее таб, а порядок
// правила кнопка о двух положениях. Приём тут классический и один на все три:
// шапка колонок, нажатие на подпись сортирует по колонке, второе нажатие
// разворачивает порядок, направление видно значком. Состав колонок у раздела
// свой, потому что и строки у них разные.
//
// Ширину колонки человек правит сам: границу в шапке тянут мышью, и ширины
// запоминаются разделом. Растяжимая колонка одна, она и подбирает остаток.
//
// Колонка описывается тут целиком: подпись в шапку, слово для подсказки
// («Сортировать по рангу», а не по имени колонки в именительном), первое
// направление порядка и ширина в точках. Колонка без first это место строки,
// которое не сортируют: хвост с кнопками. Ширины отсюда едут переменными
// корня, и по ним стоят и шапка, и строка (tblWidthsPut ниже).
//
// Ровно одна колонка раздела растяжимая (flex): она забирает остаток строки, и
// тяга границы правит не её, а соседнюю. Иначе строка вылезала бы за карточку
// и уводила раздел в горизонтальную прокрутку.
const TBL_COLS = {
  tasks: [
    // Колонка номера шире прочих на отступ строки: в нём висит кружок
    // состояния, и ширина колонки этот отступ включает. Числа тут ходят за
    // боковым отступом ячейки: с пяти точек он ушёл в двенадцать, оттуда в
    // восемь, оттуда в четыре, и колонки каждый раз ужимались на разницу.
    // Место под собственную подпись колонка обязана иметь при любом отступе, а
    // лишнего держать не должна: первое меряет TestBoardTableLabelsNotCut,
    // второе TestBoardTableCellsNoDeadSpace.
    // Подпись колонки номера это «№», а не слово «Номер»: слово со значком
    // сортировки требовало восьмидесяти точек, а сама колонка после сжатия
    // держит шестьдесят восемь (замечание 5 приёмки про промежутки между
    // колонками). Словами колонку называет подсказка кнопки сортировки.
    { key: "id", label: "№", by: "номеру", first: "asc", w: 68 },
    { key: "title", label: "Задача", by: "названию", first: "asc", flex: true },
    // Колонка хода задачи (DK-1119, макет 2a): слово этапа, круг и возраст,
    // под ними лента из восьми делений. Своей сортировки у неё нет, как и у
    // хвоста с кнопками: порядок по этапу ничего бы не сказал стабильнее
    // ранга или даты правки.
    { key: "stage", label: "", w: 112 },
    // Заголовок у ранга значком по той же причине, что у хода: замер показал,
    // что ширину колонки держит слово «Ранг» со значком направления (пятьдесят
    // четыре точки), а само содержимое двузначное число (тридцать). Колонка
    // читалась огромной при крошечном числе внутри, и человек это назвал.
    // Столбики говорят о величине оценки, сортировка и подсказка словами
    // остались на кнопке.
    { key: "rank", label: "Ранг", ico: "i-rank", by: "рангу", first: "desc", w: 36 },
    { key: "date", label: "Дата", by: "дате", first: "desc", w: 62 },
    // Колонка действий держит три кнопки значками, свои боковые отступы и
    // зазоры между ними: кнопку работы, кнопку разговора и три точки с
    // выбором подписки и уровня модели. Считается ширина по ним: тридцать
    // точек на кнопку, шесть на зазор и столько же на отступ с каждой стороны.
    // Три точки стоят у всякой строки, и колонка от состояния строки не
    // дёргается. Прежде тот же состав занимал 136 точек, и лишнее тут не в
    // кнопке, а в отступах (решение пользователя).
    { key: "act", label: "", w: 114 },
  ],
  sess: [
    // Заголовок у колонки хода значком, а не словом: слово «Ход» требовало под
    // себя восьмидесяти точек, и место это колонка ела у названия работы. Снять
    // заголовок вовсе человек не дал («ты вообще убрал название колонки Ход, от
    // этого стало только хуже»), и правильный размен тут другой: значок вместо
    // слова плюс обычный боковой отступ вместо расширенного. Сортировка от
    // этого никуда не делась, а колонку называет словами подсказка кнопки.
    { key: "live", label: "Ход", ico: "i-pulse", by: "ходу работы", first: "asc", w: 40 },
    { key: "title", label: "Работа", by: "названию работы", first: "asc", flex: true },
    // Дата последней содержательной реплики. Колонки возраста сессии рядом
    // больше нет: «Идёт» и «Активность» человек прочитал как одно и то же, а
    // полезна вторая (сессия висит третьи сутки и замолчала час назад). Возраст
    // не потерян, он уехал в подсказку этой же даты.
    { key: "moved", label: "Активность", by: "последней активности", first: "desc", w: 112 },
    // Действия сессии те же двумя значками, что и у строки доски: чат и
    // снятие. Ширина считается тем же счётом, что и у доски, только кнопок
    // тут две.
    { key: "act", label: "", w: 78 },
  ],
  drafts: [
    // Колонки одни на обе секции накопителя, согласование и разбор (DK-1564,
    // утверждённый макет): отметка выбора, номер, название, тип, ранг, цена,
    // состояние и источник записи. Дата и приоритет места не занимают: дата
    // стоит на экране записи, а уровень разбора читается колонкой ранга.
    // Отметка выбора без слова в шапке: подпись ей не нужна, подсказка кнопки
    // называет действие целиком.
    { key: "pick", label: "", w: 36 },
    { key: "id", label: "№", by: "номеру", first: "asc", w: 70 },
    { key: "title", label: "Название", by: "названию", first: "asc", flex: true },
    { key: "type", label: "Тип", w: 96 },
    // Ранг подписан словом, а не значком: колонка носит числовую сумму
    // подготовки, значок замера 2026-11-06 читался бессмысленным, и колонку
    // называет только подсказка кнопки (DK-1564, утверждённый макет).
    { key: "rank", label: "Ранг", by: "рангу", first: "desc", w: 70 },
    { key: "size", label: "Цена", w: 56 },
    { key: "state", label: "Состояние", w: 118 },
    { key: "src", label: "Задачи", w: 132 },
  ],
};

// Порядок, каким раздел открывается впервые. У доски он пустой нарочно: строки
// стоят так, как их сложила сама доска (очередь по рангу, прочие секции руками),
// и подменять этот порядок своим экран не вправе, пока человек не попросил.
const TBL_DEFAULT = {
  tasks: { col: "", dir: "" },
  sess: { col: "live", dir: "asc" },
  // Колонки даты у накопителя больше нет (DK-1564), а свежими сверху список
  // открывался и прежде: номер записи растёт по времени записи, и порядок по
  // номеру вниз говорит то же слово.
  drafts: { col: "id", dir: "desc" },
};

const TBL_SORT_KEY = {
  tasks: "devkit.dash.tasks.sort",
  sess: "devkit.dash.sess.sort",
  drafts: "devkit.dash.drafts.sort",
};

// Ключ памяти ширин свой у каждого раздела. Имя сменилось вместе с переходом
// на таблицу: прежние числа мерили колонку своей сетки, где боковые отступы
// строки лежали снаружи, и в таблице те же числа дали бы другую картинку.
const TBL_WIDE_KEY = {
  tasks: "devkit.dash.tasks.tblcols",
  sess: "devkit.dash.sess.tblcols",
  drafts: "devkit.dash.drafts.tblcols",
};

// Накопитель помнил свой порядок словом ещё до шапки (DK-353, кнопка о двух
// положениях), и ключ хранилища у него тот же. Прежние значения переводятся в
// колонку с направлением: иначе выбор человека сбросился бы на первой же
// отрисовке нового вида. Прежний выбор свежести держит номер по убыванию:
// колонки даты у таблицы больше нет, а номер записи растёт по времени записи.
const TBL_SORT_OLD = { fresh: "id:desc", title: "title:asc" };

function tblSort(sect) {
  const def = TBL_DEFAULT[sect] || { col: "", dir: "" };
  let got = "";
  try {
    got = localStorage.getItem(TBL_SORT_KEY[sect]) || "";
  } catch (err) {
    got = "";
  }
  if (TBL_SORT_OLD[got]) got = TBL_SORT_OLD[got];
  const at = got.indexOf(":");
  const col = at < 0 ? "" : got.slice(0, at);
  const dir = at < 0 ? "" : got.slice(at + 1);
  const known = (TBL_COLS[sect] || []).some((c) => c.key === col && c.first);
  if (!known || (dir !== "asc" && dir !== "desc")) return { col: def.col, dir: def.dir };
  return { col, dir };
}

function keepTblSort(sect, now) {
  try {
    localStorage.setItem(TBL_SORT_KEY[sect], now.col ? now.col + ":" + now.dir : "");
  } catch (err) {
    // Приватное окно браузера запрещает запись: выбор тогда живёт до ухода с
    // экрана, а список работает.
  }
}

// Пределы тяги. Меньше нижнего в колонке не остаётся даже подписи, выше
// верхнего одна колонка съедает строку целиком, и растяжимой не остаётся
// ничего.
const TBL_COL_MIN = 32;
const TBL_COL_MAX = 460;
// Нижний предел растяжимой колонки. Своей ширины у неё нет, она подбирает
// остаток строки, и без этого предела соседи забирали остаток до нуля: таблица
// с table-layout:fixed становится шире карточки на всю сумму колонок, кнопки
// уезжают на фон страницы, а номер задачи режется слева (снимок пользователя).
const TBL_FLEX_MIN = 160;
// Запасная мера места, когда мерить нечего: боковая колонка проекта и поля
// страницы. Настоящее место меряется живым списком, это число работает до
// первой сборки экрана.
const TBL_ROOM_SIDE = 320;

// Место, в которое таблица обязана уложиться: она стоит во всю ширину списка
// разделов, и сумма колонок больше этой ширины уводит строку за карточку.
// Меряется живой список, а не окно: панель разговора, боковая колонка и поля
// страницы съедают своё, и складывать их числами тут значило бы держать копию
// раскладки.
function tblRoom() {
  const box = typeof document !== "undefined" && document.getElementById
    ? document.getElementById("groups")
    : null;
  const live = box ? Number(box.clientWidth) || 0 : 0;
  if (live > 0) return live;
  const win = typeof window !== "undefined" && Number(window.innerWidth) || 0;
  return win > 0 ? Math.max(TBL_COL_MIN, win - TBL_ROOM_SIDE) : 0;
}

// Сколько места остаётся колонке key, если прочие стоят как стоят. Растяжимой
// оставляется её нижний предел: место при тяге берётся у соседей, а не у
// таблицы, и упор границы это ровно тот случай, когда брать больше не у кого.
function tblCap(sect, widths, key) {
  const cols = TBL_COLS[sect] || [];
  const room = tblRoom();
  if (!room) return TBL_COL_MAX;
  let others = 0;
  let flex = 0;
  for (const col of cols) {
    if (col.flex) {
      flex = TBL_FLEX_MIN;
      continue;
    }
    if (col.key !== key) others += Number(widths[col.key]) || 0;
  }
  return Math.max(TBL_COL_MIN, room - flex - others);
}

// Уложить ширины в место таблицы. Нужно это на чтении: числа в памяти человек
// натянул на широком мониторе, а открыть страницу может на узкой, и тогда
// сохранённое не влезает ни в какую тягу. Лишнее снимается долями с тех
// колонок, которым есть что отдать, чтобы ужималась широкая, а не узкая.
function tblFitWidths(sect, widths) {
  const cols = (TBL_COLS[sect] || []);
  const keys = cols.filter((col) => !col.flex).map((col) => col.key);
  const room = tblRoom();
  if (!room || !keys.length) return widths;
  const left = room - (cols.some((col) => col.flex) ? TBL_FLEX_MIN : 0);
  const sum = () => keys.reduce((was, key) => was + widths[key], 0);
  // Проходов немного и они конечны: каждый либо снимает всё лишнее, либо
  // упирает часть колонок в нижний предел и уменьшает делимое.
  for (let pass = 0; pass < 8; pass++) {
    const over = sum() - left;
    if (over <= 0) break;
    const give = keys.filter((key) => widths[key] > TBL_COL_MIN);
    const free = give.reduce((was, key) => was + widths[key] - TBL_COL_MIN, 0);
    if (!free) break;
    for (const key of give) {
      const part = Math.ceil(over * (widths[key] - TBL_COL_MIN) / free);
      widths[key] = Math.max(TBL_COL_MIN, widths[key] - Math.min(part, over));
    }
  }
  return widths;
}

// Ширины колонок раздела, какими их оставил человек. Чужие ключи и мусор из
// хранилища отбрасываются молча: ширина это удобство, и падать из-за неё
// список не должен.
function tblWidths(sect) {
  const out = {};
  let got = "";
  try {
    got = localStorage.getItem(TBL_WIDE_KEY[sect]) || "";
  } catch (err) {
    got = "";
  }
  let said = null;
  try {
    said = got ? JSON.parse(got) : null;
  } catch (err) {
    said = null;
  }
  for (const col of TBL_COLS[sect] || []) {
    if (col.flex) continue;
    const px = said && Number(said[col.key]);
    out[col.key] = Number.isFinite(px) && px > 0
      ? Math.min(TBL_COL_MAX, Math.max(TBL_COL_MIN, Math.round(px)))
      : col.w;
  }
  // Память держит то, что человек натянул, а место называет экран: ужимает
  // чтение, а не запись, иначе один заход с ноутбука обрезал бы ширины
  // навсегда.
  return tblFitWidths(sect, out);
}

function keepTblWidths(sect, widths) {
  try {
    localStorage.setItem(TBL_WIDE_KEY[sect], JSON.stringify(widths));
  } catch (err) {
    // Как и с порядком: запрет записи оставляет ширины живущими до ухода с
    // экрана, а таблица работает.
  }
}

// Ширины кладутся переменными корня, а не в разметку строк: строк на экране
// сотня, а перерисовка списка идёт по кругу, и вписывать сетку в каждую
// значило бы переписывать её на каждом тике опроса. Правило сетки лежит в css
// один раз и читает эти переменные, а узкий экран их просто не спрашивает.
function tblWidthsAll() {
  for (const sect of Object.keys(TBL_COLS)) tblWidthsPut(sect);
}

function tblWidthsPut(sect) {
  const widths = tblWidths(sect);
  const root = document.documentElement;
  if (!root || !root.style || !root.style.setProperty) return widths;
  for (const key of Object.keys(widths)) {
    root.style.setProperty("--tc-" + sect + "-" + key, widths[key] + "px");
  }
  return widths;
}

// Что станет с порядком от нажатия на подпись: чужая колонка открывается своим
// первым направлением, своя разворачивается.
function tblSortNext(sect, col) {
  const now = tblSort(sect);
  const def = (TBL_COLS[sect] || []).find((c) => c.key === col);
  if (!def || !def.first) return now;
  if (now.col !== col) return { col, dir: def.first };
  return { col, dir: now.dir === "asc" ? "desc" : "asc" };
}

// Отпечаток шапки: от порядка зависит и подсветка колонки, и значок
// направления, и без него шапка держала бы значок там, где он уже не стоит.
function tblHeadSign(sect) {
  const now = tblSort(sect);
  return sect + "|" + now.col + "|" + now.dir;
}

// Какую колонку двигает граница между i-й и следующей. Растяжимая колонка
// забирает остаток строки, своей ширины у неё нет вовсе, и тянуть её саму
// нечем. Поэтому граница левее растяжимой правит колонку слева от себя, а
// граница правее правит колонку справа от себя обратным ходом: курсор в обоих
// случаях едет туда, куда его тянут, а место отдаёт и забирает растяжимая.
//
// Счёт при таком правиле сходится: границ ровно столько же, сколько колонок со
// своей шириной, и у каждой такой колонки своя ручка. Прежнее правило («граница
// правит колонку слева, а у растяжимой соседнюю справа») оставляло последнюю
// колонку без ручки вовсе: колонку действий было не ужать, а соседнюю двигали
// сразу две границы (замечание пользователя).
function tblGripAim(cols, at) {
  const flexAt = cols.findIndex((col) => col.flex);
  if (flexAt < 0 || at < flexAt) {
    const own = cols[at];
    return own && !own.flex ? { key: own.key, sign: 1 } : null;
  }
  const next = cols[at + 1];
  return next && !next.flex ? { key: next.key, sign: -1 } : null;
}

// Тяга границы колонки. Ширина считается от той, что была на нажатии, а не от
// замера узла: замерять сетку по ходу движения значит гонять раскладку на
// каждый пиксель, а число у нас и так своё.
function tblGrip(sect, aim, onDone) {
  const grip = el("span", "tblg");
  grip.setAttribute("role", "separator");
  grip.setAttribute("aria-label", "Потянуть границу колонки");
  let from = 0;
  let was = 0;
  const move = (ev) => {
    const widths = tblWidths(sect);
    // Верхний упор считается по месту таблицы, а не одним числом на все
    // колонки: тяга обязана останавливаться там, где растяжимой колонке
    // остаётся её нижний предел, иначе строка вылезает за карточку.
    const cap = Math.min(TBL_COL_MAX, tblCap(sect, widths, aim.key));
    const px = Math.min(cap,
      Math.max(TBL_COL_MIN, was + (Number(ev.clientX) - from) * aim.sign));
    widths[aim.key] = Math.round(px);
    keepTblWidths(sect, widths);
    tblWidthsPut(sect);
  };
  const up = () => {
    document.removeEventListener("pointermove", move);
    document.removeEventListener("pointerup", up);
    if (grip.classList) grip.classList.remove("on");
    // Пока граница едет, курсор ходит по подписям колонок, и браузер выделяет
    // их текст синим: тяга выглядела бы выделением строки, а не тягой.
    if (document.body && document.body.classList) document.body.classList.remove("tbldrag");
    if (onDone) onDone();
  };
  grip.addEventListener("pointerdown", (ev) => {
    if (ev.stopPropagation) ev.stopPropagation();
    if (ev.preventDefault) ev.preventDefault();
    from = Number(ev.clientX) || 0;
    was = tblWidths(sect)[aim.key] || 0;
    grip.classList.add("on");
    if (document.body && document.body.classList) document.body.classList.add("tbldrag");
    document.addEventListener("pointermove", move);
    document.addEventListener("pointerup", up);
  });
  // Двойное нажатие возвращает колонке её ширину по умолчанию: промахнувшись
  // тягой, человек иначе подгонял бы точки обратно на глаз.
  grip.addEventListener("dblclick", (ev) => {
    if (ev.stopPropagation) ev.stopPropagation();
    const def = (TBL_COLS[sect] || []).find((c) => c.key === aim.key);
    if (!def) return;
    const widths = tblWidths(sect);
    widths[aim.key] = def.w;
    keepTblWidths(sect, widths);
    tblWidthsPut(sect);
    if (onDone) onDone();
  });
  return grip;
}

// Таблица раздела. Списки стояли на своей сетке: шапка одним гридом, строки
// другим, ширины связывались переменными, и подписи всё равно вставали мимо
// ячеек. Теперь это настоящая таблица браузера, и колонки раскладывает движок:
// table-layout:fixed читает ширины из colgroup, а место ячейки в строке от
// места подписи в шапке не отличается ничем, потому что колонка у них одна.
function tblTable(sect) {
  return el("table", "tbl t-" + sect);
}

// Колонки таблицы. Ширины лежат переменными корня (tblWidthsPut выше), и col
// читает их оттуда: тяга границы правит переменную, а таблица встаёт заново
// сама, без пересборки разметки. Растяжимой колонке ширины не назначается
// вовсе, остаток строки движок отдаёт ей.
function tblColgroup(sect) {
  const group = el("colgroup");
  for (const col of TBL_COLS[sect] || []) {
    const one = el("col", "cw-" + col.key);
    if (!col.flex) {
      one.style.width = "var(--tc-" + sect + "-" + col.key + ", " + col.w + "px)";
    }
    group.append(one);
  }
  return group;
}

// Полоса во всю ширину таблицы: заголовок секции, подпись яруса, щель жеста и
// слово пустого списка стоят строкой с одной ячейкой на все колонки. Начинка
// кладётся в ячейку, а не в саму строку: подача у этих полос прежняя, и своих
// стилей им заводить не надо.
function tblBand(sect, cls) {
  const tr = el("tr", "band" + (cls ? " " + cls : ""));
  const cell = el("td", "bcell");
  cell.setAttribute("colspan", String((TBL_COLS[sect] || []).length));
  tr.append(cell);
  return { tr, cell };
}

// Ячейка строки с начинкой в ряд. Флексом сама ячейка быть не может: table-cell
// с чужим display перестаёт быть ячейкой таблицы, движок заворачивает её в
// безымянную, и колонка уезжает. Поэтому ряд живёт вложенной коробкой, а
// ячейка остаётся ячейкой.
function tblCell(cls) {
  const cell = el("td", cls);
  const box = el("span", "cin");
  cell.append(box);
  return { cell, box };
}

// Шапка колонок. Направление рисуется значком свёртки: своих стрелок у статики
// нет, а этот набор уже лежит в разметке и читается тем же жестом, вверх это
// по возрастанию. Ячейка шапки это th той же колонки, что и ячейка строки:
// подпись стоит над своей ячейкой не по нашему счёту точек, а потому что
// колонка у них общая.
function tblHead(sect, onPick) {
  const now = tblSort(sect);
  tblWidthsPut(sect);
  const head = el("thead");
  const row = el("tr", "tblh h-" + sect);
  head.append(row);
  const cols = TBL_COLS[sect] || [];
  cols.forEach((col, at) => {
    const cell = el("th", "tblc");
    cell.setAttribute("scope", "col");
    // Ключ колонки стоит в разметке: по нему колонку находят стенды и правила
    // стилей, а подпись у колонки состояния пустая, и звать её больше нечем.
    cell.setAttribute("data-col", col.key);
    if (!col.first) {
      cell.append(el("span", "tbln", col.label || ""));
    } else {
      const on = now.col === col.key;
      const btn = el("button", "tblb" + (on ? " tblon" : ""));
      btn.type = "button";
      // Подпись колонки бывает словом и бывает значком. Значок занимает место
      // одной буквы, а сортировку и подсказку несёт та же кнопка: колонка
      // остаётся подписанной, просто подпись у неё рисованная.
      if (col.ico) {
        const mark = el("span", "tblico");
        mark.append(icon(col.ico));
        btn.append(mark);
      } else {
        btn.append(el("span", "tbll", col.label));
      }
      if (on) btn.append(icon(now.dir === "asc" ? "i-unfold" : "i-fold"));
      // Подсказка говорит, что случится от нажатия, и говорит по-русски:
      // прежнее «Поставить список по колонке» человек читать отказался.
      // Колонка, подписанная значком, называет себя тут же словами: одно
      // «развернуть порядок» над рисунком ничего не называет.
      const worded = col.label && !col.ico;
      const say = on
        ? (worded ? "Развернуть порядок" : "Развернуть порядок по " + col.by)
        : "Сортировать по " + col.by;
      withTip(btn, say);
      btn.setAttribute("aria-label", say);
      btn.addEventListener("click", (ev) => {
        ev.stopPropagation();
        keepTblSort(sect, tblSortNext(sect, col.key));
        onPick();
      });
      cell.append(btn);
    }
    // Граница тянется у всякой колонки, кроме последней: справа от неё двигать
    // нечего. Жест живёт широким экраном, на узком строка раскладывается по
    // областям и колонок там нет вовсе (css гасит саму ручку).
    const aim = at + 1 < cols.length ? tblGripAim(cols, at) : null;
    if (aim) cell.append(tblGrip(sect, aim));
    row.append(cell);
  });
  return head;
}

// Тело таблицы под шапкой. Разделов у доски четыре, и каждый идёт своим tbody:
// перерисовка по ключам ходит внутрь одного тела, а соседние секции стоят
// нетронутыми.
function tblBodyItem(key, sign, items, cls) {
  return {
    key,
    sign,
    make: () => {
      const body = el("tbody", cls || "");
      sync(body, items);
      return body;
    },
    fill: (body) => { sync(body, items); },
  };
}

// Сравнение двух строк по колонке. Наружу отдаётся готовая функция сортировки:
// раздел даёт свой съёмник значений, а направление и разбор равных одни на все
// три списка.
function tblSorted(list, sect, valueOf, tieOf) {
  const now = tblSort(sect);
  if (!now.col) return list.slice();
  const dir = now.dir === "asc" ? 1 : -1;
  return list.slice().sort((a, b) => {
    const av = valueOf(a, now.col);
    const bv = valueOf(b, now.col);
    let by = 0;
    if (typeof av === "string" || typeof bv === "string") {
      by = String(av || "").localeCompare(String(bv || ""), "ru");
    } else {
      by = (Number(av) || 0) - (Number(bv) || 0);
    }
    if (by) return by * dir;
    // Равные значения разбираются вторым ключом раздела, а не оставляются на
    // произвол движка: список, переставляющийся сам по себе между обновлениями,
    // читается как поломка. Направление уезжает туда же: у дня записи второй
    // ключ это её номер, и в перевёрнутом списке он обязан перевернуться тоже.
    return tieOf ? tieOf(a, b, now.dir) : 0;
  });
}


function boardKindBar(project, kind) {
  const bar = el("div", "ktabs");
  const now = boardKindNow(kind);
  for (const [key, label] of boardKinds()) {
    const btn = el("button", "ktab" + (key === now ? " onktab" : ""), label);
    btn.type = "button";
    btn.dataset.kind = key;
    // Число стоит баджем у каждого счётного таба, а не у одного, иначе
    // счётчик читается как признак самого таба (замечание пользователя).
    const n = shownCounts[key] || 0;
    if (n) btn.append(el("span", "n", String(n)));
    btn.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (key === now) return;
      goKeepingChat(boardKindHash(project, key));
    });
    bar.append(btn);
  }
  return bar;
}

// Отпечаток нарисованной доски: строки как они есть, число живых работ (по
// нему стоит бадж таба) и список подписок (из него собрана кнопка запуска). Всё
// прочее в ответе ручки экрана не касается, и класть его в отпечаток значит
// перерисовывать список от чужого движения: время последнего хода работы
// меняется каждые несколько секунд, а строки задач от него не зависят.
function boardPaintSign(board, works) {
  const rows = [];
  for (const sec of board.sections || []) {
    for (const row of sec.rows || []) rows.push(JSON.stringify(row));
  }
  return rows.join("\n") + "|" + ((works || []).length) + "|" + harnessSign() +
    "|" + (freshRow || "");
}

// Что нарисовано на доске сейчас: экран и отпечаток его данных.
let boardPainted = { screen: "", sign: "" };

function taskValue(row, col) {
  if (col === "title") return String(row.title || "");
  if (col === "rank") return Number(row.r) || 0;
  if (col === "date") return String(row.moved || "");
  return rowNum(row.id);
}

// Строки секции в том порядке, какой выбрала шапка. Пустая колонка это порядок
// самой доски, и тогда список не трогается вовсе: очередь стоит по рангу,
// прочие секции руками, и подменять это своим порядком экран не вправе.
function tasksSorted(rows) {
  return tblSorted(rows, "tasks", taskValue, (a, b) => rowNum(a.id) - rowNum(b.id));
}

// Строка, за которой опрос обязан ходить: та, что двинется сама, без нашего
// нажатия. Поводов три, и все три это чужой ход, а не наш: живая работа за
// строкой любого рода, ожидание ответа человека и живая сессия с тем же ID в
// списке работ.
//
// Прежде круг заводила одна tmux-работа, то есть строка, уже стоящая под
// «Стопом». Переход он умел заметить ровно один, конец работы, а начало
// проспал: агент, вставший с вопросом к человеку, идёт по всему серверу
// разговором (tmuxTalk), признака работы у строки нет, круга нет. Человек
// отвечал агенту в чате, агент шёл дальше, а «Стоп» на строке не вставал до
// перезагрузки страницы (живой случай пользователя). Замкнуто это было само на
// себя: круг узнавал о ходе по тому же признаку, ради которого и заводился.
//
// Ожидание тут повод наравне с работой: ответ снимает признак, и следующий же
// заход круга видит ход. Строка с кончившимися сессиями (gone) сама не
// двинется, и за ней круг не ходит.
function rowMoves(row, byID) {
  if (!row || !row.id) return false;
  if (row.waiting) return true;
  if (row.run && row.run !== "gone") return true;
  // Живой разговор о строке двигает её так же, как работа. Первая же команда
  // доски заявит работу, и признак строки сменится без нашего нажатия.
  if (rowTalkLive(row)) return true;
  const w = byID.get(row.id);
  return Boolean(w && w.live && w.live !== WORK_DEAD);
}

// Живая сессия проекта, ещё не назвавшая своей строки. Работой она становится
// не подъёмом, а первой командой доски (agentctl stage, taskctl move), и до неё
// строки у сессии нет вовсе. Круг, заведённый только по строкам, этот переход
// проспать обязан: строка узнаёт о работе тем же заходом, которого нет.
//
// Живой случай приёмки DK-716: человек написал в чат по задаче, работа
// открылась через полминуты, а кнопка «Выполнить» так и стояла вместо «Стопа»
// до перезагрузки страницы.
function workMoves(w) {
  return Boolean(w && w.live && w.live !== WORK_DEAD);
}

// Идёт ли доске опрос: хватает одной строки, которая может двинуться сама, либо
// одной живой сессии, которая эту строку вот-вот присвоит.
function boardMoves(board, works) {
  const byID = new Map();
  for (const w of works || []) {
    if (w && w.id && !byID.has(w.id)) byID.set(w.id, w);
  }
  if ((works || []).some(workMoves)) return true;
  return (board.sections || []).some((sec) =>
    (sec.rows || []).some((row) => rowMoves(row, byID)));
}

function renderBoard(project, board, works, lag) {
  const groups = document.getElementById("groups");
  // Число задач считается по самой доске: секции у неё те же, что и на экране.
  let rowsN = 0;
  for (const sec of board.sections || []) rowsN += (sec.rows || []).length;
  countsSet({ tasks: rowsN, sess: (works || []).length });
  const items = [];
  // Доска позади origin и догон не прошёл: строка стоит над списком, чтобы
  // устаревшие строки читались после объяснения, почему им нельзя верить.
  if (lag) {
    items.push({
      key: "board-lag",
      sign: lag,
      make: () => {
        const line = el("div", "blag");
        line.append(el("span", "stale", lag));
        return line;
      },
    });
  }
  items.push({
    key: "board-kind",
    // Отпечаток несёт открытый таб и числа на нём: от первого зависит
    // подсветка, от вторых баджи.
    sign: [project, "tasks", rowsN, (works || []).length, shownCounts.drafts].join("|"),
    make: () => boardKindBar(project, "tasks"),
  });
  // Доска это одна таблица на все четыре секции, а не таблица на секцию: шапка
  // колонок тогда одна, стоит она в той же таблице, что и строки, и колонки у
  // них общие. Секция идёт своим tbody с заголовком-полосой сверху.
  const parts = [{
    key: "cols",
    sign: "cols",
    make: () => tblColgroup("tasks"),
  }, {
    key: "head",
    sign: tblHeadSign("tasks"),
    make: () => tblHead("tasks", () => { renderBoard(project, board, works, lag); }),
  }];
  // Полосы кнопок под табами больше нет: «Черновики» переехали в левое меню
  // отдельным разделом со своим адресом, а «Новая задача» в шапку рядом с
  // поиском. Обе мозолили глаза на самой доске, ради которой экран и открыт
  // (замечание пользователя).
  const byKey = {};
  for (const sec of board.sections || []) byKey[sec.key] = sec;
  // Строка Backlog с незакрытым маркером «после DK-NNN» показывается в Blocked
  // нижним ярусом: запустить её нельзя, а в очереди она отвечала не на тот
  // вопрос, ради которого очередь и открывают («чем заняться сейчас»). Доска в
  // git от этого не меняется: статус строки прежний, это группировка вида.
  // Держат строку неснятые рёбра, их считает taskctl полем held_by (решение 2
  // LLD DK-933): ребро снимает слияние работы предпосылки в main либо её
  // закрытие, а маркер after живёт до закрытия и держать строку не должен.
  const holdersOf = (row) => row.held_by || [];
  const backRows = (byKey.backlog && byKey.backlog.rows) || [];
  const freeRows = backRows.filter((row) => !holdersOf(row).length);
  const heldRows = backRows.filter((row) => holdersOf(row).length);
  // Снимок нарисованной очереди: по нему жест считает коридор и щели, и берётся
  // он с той же доски, которой нарисован список.
  backlogView = { project, rows: freeRows };
  for (const key of SECTION_ORDER) {
    let sec = byKey[key];
    // Ждущие задач строки есть, а секции с доски не пришло вовсе: рисуем её
    // сами, иначе они пропали бы с экрана вместе со своим ярусом.
    if (!sec && key === "blocked" && heldRows.length) sec = { key, title: "Blocked", rows: [] };
    if (!sec) continue;
    const parked = key === "blocked" ? sec.rows || [] : [];
    const secRows = key === "backlog" ? freeRows
      : key === "blocked" ? parked.concat(heldRows) : sec.rows || [];
    const rows = [{
      key: "shead",
      sign: sec.title + "|" + secRows.length,
      make: () => {
        const band = tblBand("tasks", "secband");
        const head = el("div", "shead", sec.title);
        // Backlog стоит по рангу, и счётчик говорит это же: надписью под
        // формой задачи порядок объяснять больше не надо.
        head.append(el("span", "n", secRows.length + (key === "backlog" ? ", по рангу" : "")));
        band.cell.append(head);
        return band.tr;
      },
    }];
    for (const item of key === "blocked"
      ? blockedItems(project, tasksSorted(parked), tasksSorted(heldRows))
      : tasksSorted(secRows).map((row) => ({
        key: row.id,
        sign: rowSign(row, key),
        make: () => renderRow(project, row, key),
      }))) {
      rows.push(item);
    }
    if (rows.length === 1) {
      rows.push({
        key: "empty",
        sign: "",
        make: () => {
          const band = tblBand("tasks", "bempty");
          band.cell.append(el("div", "empty", "Нет."));
          return band.tr;
        },
      });
    }
    // Отпечаток тела собран из отпечатков строк: не изменилась ни одна, значит
    // внутрь секции можно не заходить вовсе.
    parts.push(tblBodyItem("sec-" + key, rows.map((r) => r.key + "=" + r.sign).join("\n"),
      rows, "tsec"));
  }
  items.push({
    key: "board-table",
    sign: parts.map((p) => p.key + "=" + p.sign).join("\n"),
    make: () => {
      const table = tblTable("tasks");
      sync(table, parts);
      return table;
    },
    fill: (table) => { sync(table, parts); },
  });
  items.push({ key: "board-fab", sign: project, make: () => newTaskFab(project) });
  sync(groups, items);
}

// Перетаскивание строки в очереди (LLD DK-328, решение 1). Порядок Backlog
// выводится из ранга, класть строку в позицию нечем, и жест правит ровно одно
// слагаемое, ценность: серьёзность это суждение об ущербе и полоса, её
// перетаскиванием не двигают вовсе; неопределённость снимается разбором, а не
// желанием; поправка на баг привязана к типу строки; рычаг проверяется, а не
// назначается.
//
// Отсюда коридор строки: при серьёзности S и сумме прочих мягких слагаемых M
// доступны ранги от S+M до S+M+10, и полосу серьёзности такой коридор не
// переезжает никогда, десять меньше двадцати пяти. Считает целевой ранг щели
// клиент, но это превью по той доске, которую видел экран: доску правят
// соседние сессии и цикл цели, а фактическое место называет ответ ручки.
const DRAG_HOLD = 400;
const DRAG_SLOP = 6;
const DRAG_LIT = 2400;

// Строки очереди в том порядке, в каком они нарисованы: жест считает по ним, а
// не по разметке, потому что ранг с номером в разметке не лежат.
let backlogView = { project: "", rows: [] };

// Живой жест: от нажатия до броска. Между обновлениями экрана состояния клиент
// не держит нигде, и это не исключение: строку либо держат прямо сейчас, либо
// жеста нет.
let drag = null;

function dragOn() {
  return Boolean(drag && drag.on);
}

// Клик, который остался от броска: браузер шлёт его тем же нажатием, и без
// этого каждый жест кончался бы заходом внутрь задачи.
let dragClick = false;

function dragAteClick() {
  if (!dragClick) return false;
  dragClick = false;
  return true;
}

// Номер строки: вторым ключом сортировки очереди идёт он, возрастанием
// (insertIdx в tools/taskctl/board.go).
function rowNum(id) {
  const hit = /(\d+)\s*$/.exec(String(id || ""));
  return hit ? Number(hit[1]) : 0;
}

// Коридор строки: пол, потолок, сегодняшняя ценность и сегодняшний ранг.
// Слагаемых не пять, значит и коридора нет: такую строку жест не берёт.
function dragCorridor(row) {
  const parts = (row && row.r_parts) || [];
  if (parts.length !== RANK_PARTS.length) return null;
  const low = parts[0] + parts[2] + parts[3] + parts[4];
  return { low, high: low + 10, value: parts[1], r: low + parts[1] };
}

// Полоса P считается из суммы ранга (bucket в tools/taskctl/board.go), рукой
// не ставится. У верхнего края коридора мягкие слагаемые под потолок как раз
// перетаскивают строку через порог, и молчать об этом нельзя: полоса
// единственное, что видно на доске без разворота ранга.
function rankBand(r) {
  if (r >= 75) return "P0";
  if (r >= 50) return "P1";
  if (r >= 25) return "P2";
  return "P3";
}

// Какие ранги вообще ставят строку в эту щель, без оглядки на коридор: ниже
// соседа сверху и выше соседа снизу по паре ключей «ранг убыванием, номер
// возрастанием». Пустой промежуток (low больше high) значит щель, в которую
// строка не встаёт никаким рангом: так выходит у соседей с общим рангом и у
// соседей с соседними рангами, когда номер строки не попадает между их
// номерами.
function gapNeed(above, below, num) {
  const low = below ? below.r + (num < rowNum(below.id) ? 0 : 1) : 0;
  const high = above ? above.r - (num > rowNum(above.id) ? 0 : 1) : 100;
  return { low, high };
}

// Причина, по которой щель мертва. Слов тут два случая: строка не встаёт между
// этими соседями ни одним рангом, и щель просит ранг за краем коридора.
function gapWhy(cor, above, below, num, id) {
  const need = gapNeed(above, below, num);
  if (need.low > need.high) {
    const up = num < rowNum(above.id) ? above.r : above.r + 1;
    const down = num > rowNum(below.id) ? below.r : below.r - 1;
    return "места нет: между " + above.id + " и " + below.id + " строка " + id +
      " не встаёт ни одним рангом, выше " + above.id + " ставит ранг " + up +
      ", ниже " + below.id + " ранг " + down;
  }
  return need.low > cor.high ? dragCeil(cor, id) : dragFloor(cor, id);
}

function dragCeil(cor, id) {
  return "выше не поднять: жест правит только ценность, и её потолок даёт " +
    id + " ранг " + cor.high;
}

function dragFloor(cor, id) {
  return "ниже не опустить: жест правит только ценность, и её пол даёт " +
    id + " ранг " + cor.low;
}

// Куда целится щель под номером gap: щель ноль это место над первой чужой
// строкой, щель N это место под последней. Из подходящих рангов берётся
// ближайший к сегодняшнему, а на равном расстоянии меньший: жест меняет
// ценность ровно настолько, насколько нужно, чтобы встать на выбранное место,
// и не раздувает её впрок.
function gapAim(list, id, gap) {
  const rows = list || [];
  const cor = dragCorridor(rows.find((row) => row.id === id));
  if (!cor) return null;
  const rest = rows.filter((row) => row.id !== id);
  const above = gap > 0 ? rest[gap - 1] : null;
  const below = gap < rest.length ? rest[gap] : null;
  const num = rowNum(id);
  const aim = { above, below, r: null, value: null, why: "" };
  for (let r = cor.low; r <= cor.high; r += 1) {
    if (above && !(r < above.r || (r === above.r && num > rowNum(above.id)))) continue;
    if (below && !(r > below.r || (r === below.r && num < rowNum(below.id)))) continue;
    if (aim.r === null || Math.abs(r - cor.r) < Math.abs(aim.r - cor.r)) aim.r = r;
  }
  if (aim.r === null) {
    aim.why = gapWhy(cor, above, below, num, id);
    return aim;
  }
  aim.value = aim.r - cor.low;
  return aim;
}

// Ярлык, который едет со строкой, пока её держат: что станет с рангом, с
// ценностью и с полосой. Мёртвая щель говорит свою причину тем же ярлыком:
// молчащий под пальцем жест неотличим от сломанного.
function dragTagText(cor, aim) {
  if (!aim || aim.r === null) return (aim && aim.why) || "";
  if (aim.r === cor.r) return "ранг " + cor.r + ", ценность " + cor.value + ": место то же";
  let text = "ранг " + cor.r + " -> " + aim.r +
    ", ценность " + cor.value + " -> " + aim.value;
  if (rankBand(aim.r) !== rankBand(cor.r)) {
    text += ", полоса " + rankBand(cor.r) + " -> " + rankBand(aim.r);
  }
  return text;
}

function wireDrag(project, tr, row) {
  tr.addEventListener("pointerdown", (ev) => { dragTake(project, tr, row, ev); });
  tr.addEventListener("pointermove", (ev) => { dragMove(ev); });
  tr.addEventListener("pointerup", (ev) => { dragDrop(ev); });
  tr.addEventListener("pointercancel", () => { dragQuit(); });
  // Прокрутку под взятой строкой отменяет обработчик, а не стили. Судьбу
  // касания браузер решает по первому движению пальца и смотрит при этом на
  // touch-action, каким он был в момент касания: класс, приезжающий через
  // 400 мс удержания, ему уже не указ. Не отменив это движение, касание уезжает
  // прокруткой, указатель отменяется (pointercancel), и жест умирает, не
  // начавшись: браузерная приёмка нашла ровно это. Слушатель нарочно не
  // passive, только такому браузер разрешает отменить прокрутку, а до взятия
  // строки он ничего не отменяет, и список листается пальцем как прежде.
  tr.addEventListener("touchmove", (ev) => {
    if (!dragOn()) return;
    if (ev.cancelable) ev.preventDefault();
  }, { passive: false });
}

function dragTake(project, tr, row, ev) {
  if (drag || (ev.button !== undefined && ev.button !== 0)) return;
  // Нажатие на кнопку строки жестом не становится: у кнопки запуска, суммы
  // ранга и выбора подписки свои дела.
  if (ev.target && ev.target.closest && ev.target.closest("button, select, a")) return;
  if (!tr.parentElement || !dragCorridor(row)) return;
  drag = {
    project, row, tr, id: row.id, card: tr.parentElement,
    y: ev.clientY, on: false, hold: 0, gap: -1, aim: null, marks: [], slots: [],
  };
  if (ev.pointerType === "touch") {
    // Пальцем строка берётся долгим нажатием: короткое касание по-прежнему
    // открывает задачу, а пролистывание списка остаётся пролистыванием
    // (телефонная доска DK-285).
    drag.hold = setTimeout(() => { dragStart(ev.pointerId); }, DRAG_HOLD);
  }
}

function dragMove(ev) {
  if (!drag) return;
  const dy = ev.clientY - drag.y;
  if (!drag.on) {
    // Палец поехал раньше, чем строка взялась: это пролистывание, и жест
    // снимается вовсе. Мышью строка берётся сразу, порог тут только затем,
    // чтобы клик остался кликом.
    if (ev.pointerType === "touch") {
      if (Math.abs(dy) > DRAG_SLOP) dragQuit();
      return;
    }
    if (Math.abs(dy) < DRAG_SLOP) return;
    dragStart(ev.pointerId);
  }
  // Пока строку держат, список под ней не прокручивается: жест и прокрутка
  // спорят за одно движение пальца.
  if (ev.cancelable && ev.preventDefault) ev.preventDefault();
  dragAim(ev.clientY);
}

function dragStart(pointerId) {
  if (!drag || drag.on) return;
  clearTimeout(drag.hold);
  drag.on = true;
  drag.tr.classList.add("dragrow");
  if (drag.tr.setPointerCapture && pointerId !== undefined) {
    drag.tr.setPointerCapture(pointerId);
  }
  dragDraw();
  dragAim(drag.y);
}

// Коридор рисуется прямо на списке: за его краем строки приглушены, у самого
// края стоит причина, а живые щели подписаны рангом, который в них нужен.
// Мёртвая щель внутри коридора подписана словами: там места нет ни одному
// рангу, и молчащая щель выглядела бы промахом руки.
function dragDraw() {
  const list = backlogView.rows || [];
  const cor = dragCorridor(drag.row);
  drag.list = list;
  drag.cor = cor;
  const rest = list.filter((row) => row.id !== drag.id);
  for (const row of rest) {
    const node = findKey(drag.card, row.id);
    if (node && (row.r > cor.high || row.r < cor.low)) node.classList.add("dimrow");
  }
  drag.aims = [];
  for (let gap = 0; gap <= rest.length; gap += 1) {
    drag.aims.push(gapAim(list, drag.id, gap));
  }
  let first = -1;
  let last = -1;
  drag.aims.forEach((aim, gap) => {
    if (!aim || aim.r === null) return;
    if (first < 0) first = gap;
    last = gap;
  });
  drag.aims.forEach((aim, gap) => {
    let cls = "gslot";
    let text = "";
    if (aim && aim.r !== null) {
      cls += " glive";
      text = "ранг " + aim.r;
    } else if (gap > first && gap < last) {
      cls += " gdead";
      text = aim.why;
    } else if (gap === first - 1) {
      cls += " gedge";
      text = dragCeil(cor, drag.id);
    } else if (gap === last + 1) {
      cls += " gedge";
      text = dragFloor(cor, drag.id);
    } else {
      // Дальше края коридора подписывать нечего: там уже приглушено.
      return;
    }
    // Щель это строка таблицы во всю ширину: между строками секции вставить
    // коробку больше нельзя, там живут только строки.
    const band = tblBand("tasks", "gslot-band");
    const mark = el("div", cls, text);
    band.cell.append(mark);
    const at = gap < rest.length ? findKey(drag.card, rest[gap].id) : null;
    drag.card.insertBefore(band.tr, at);
    drag.slots[gap] = mark;
    drag.marks.push(band.tr);
  });
  // Середины строк снимаются один раз, после расстановки щелей: дальше картинка
  // стоит на месте, и щель под пальцем считается по снимку, а не по едущей
  // раскладке.
  drag.mids = rest.map((row) => {
    const node = findKey(drag.card, row.id);
    if (!node) return 0;
    const box = node.getBoundingClientRect();
    return box.top + box.height / 2;
  });
  // Ярлык пересчёта едет в ячейке названия: приписать его самой строке нельзя,
  // в строке таблицы живут только ячейки.
  drag.tag = el("span", "dtag", "");
  // Ярлык стоит в ячейке названия своей строкой под ней, а не в ряду с
  // заголовком: в ряду он отнимал бы у названия половину колонки.
  const box = drag.tr.querySelector(".tt");
  (box || drag.tr).append(drag.tag);
}

function dragAim(y) {
  if (!drag || !drag.on) return;
  let gap = 0;
  while (gap < drag.mids.length && drag.mids[gap] < y) gap += 1;
  if (gap === drag.gap) return;
  if (drag.slots[drag.gap]) drag.slots[drag.gap].classList.remove("gnow");
  if (drag.slots[gap]) drag.slots[gap].classList.add("gnow");
  drag.gap = gap;
  drag.aim = drag.aims[gap];
  drag.tag.textContent = dragTagText(drag.cor, drag.aim);
}

// Строка отпущена: щели, приглушение и ярлык снимаются, а правка уезжает
// ручкой. Место, откуда строку взяли, правкой не считается, и запроса за ним
// не уходит.
function dragDrop() {
  if (!drag) return;
  if (!drag.on) {
    dragQuit();
    return;
  }
  const { project, id, cor, aim } = drag;
  dragQuit();
  if (!aim || aim.r === null) {
    sayResult(aim ? aim.why : "", true);
    return;
  }
  if (aim.r === cor.r) return;
  dragSend(project, id, cor, aim).catch(console.error);
}

function dragQuit() {
  if (!drag) return;
  clearTimeout(drag.hold);
  if (drag.on) dragClick = true;
  for (const mark of drag.marks) mark.remove();
  if (drag.tag) drag.tag.remove();
  drag.tr.classList.remove("dragrow");
  for (const row of drag.list || []) {
    const node = findKey(drag.card, row.id);
    if (node) node.classList.remove("dimrow");
  }
  drag = null;
}

// Правка уезжает тем же путём, что и от формы задачи: PATCH со слагаемыми, а
// дальше taskctl set --rank. Своей записи в docs/TASKS.md дашборд не заводит,
// порядок строк переставляет утилита.
async function dragSend(project, id, cor, aim) {
  sayResult(id + ": ценность " + cor.value + " -> " + aim.value + "...");
  const r = await api(taskPath(project, id), {
    method: "PATCH", body: { r_parts: [null, aim.value, null, null, null] },
  });
  if (!r.ok) {
    sayResult(r.body.error || "", true);
    return;
  }
  await refresh();
  const place = r.body.place || null;
  dragLit(id);
  sayDrop(dropText(id, cor, aim, place), () => { dragBack(project, id, cor, place); });
}

// Строка результата пишется по факту записи, а не по превью: в ответе ручки
// стоит свежая разбивка и соседи по доске. Разошёлся факт с превью, значит так
// и сказано: уехать могли соседи, а не решение человека.
function dropText(id, cor, aim, place) {
  const r = place ? place.r : aim.r;
  const parts = (place && place.r_parts) || [];
  const value = parts.length ? parts[1] : aim.value;
  let text = id + ": ценность " + cor.value + " -> " + value +
    ", ранг " + cor.r + " -> " + r;
  const band = (place && place.p) || rankBand(r);
  if (band !== rankBand(cor.r)) text += ", полоса " + rankBand(cor.r) + " -> " + band;
  return text + ". " + dropWhere(aim, place);
}

function dropWhere(aim, place) {
  if (!place) return "Место строки в очереди сервер не назвал";
  const above = place.above ? place.above.id : "";
  const below = place.below ? place.below.id : "";
  const same = above === (aim.above ? aim.above.id : "") &&
    below === (aim.below ? aim.below.id : "");
  const head = same ? "Строка встала " : "Доска успела уехать, строка встала ";
  if (above && below) return head + "между " + above + " и " + below;
  if (below) return head + "первой в очереди, перед " + below;
  if (above) return head + "последней в очереди, после " + above;
  return head + "единственной строкой в очереди";
}

// «Вернуть» кладёт обратно слагаемые, а не место: пока человек читал строку
// результата, соседи могли переехать сами. Ожидаемая разбивка едет вместе с
// правкой, и чужую руку ручка отбивает словами, а не затирает молча.
async function dragBack(project, id, cor, place) {
  sayResult("возврат ценности " + id + "...");
  const body = { r_parts: [null, cor.value, null, null, null] };
  if (place && place.r_parts) body.expect_r_parts = place.r_parts;
  const r = await api(taskPath(project, id), { method: "PATCH", body });
  if (!r.ok) {
    sayResult(r.body.error || "", true);
    return;
  }
  await refresh();
  dragLit(id);
  sayResult(id + ": ценность вернулась на " + cor.value + ", ранг " + cor.r);
}

// Что изменилось, видно в самой строке: слагаемые ранга и чип полосы
// подсвечиваются на пару секунд после броска. Строка при этом переехала на
// новое место, и найти её глазами иначе нечем.
function dragLit(id) {
  const node = findKey(document.getElementById("groups"), id);
  if (!node) return;
  node.classList.add("litrow");
  setTimeout(() => { node.classList.remove("litrow"); }, DRAG_LIT);
}

// Строка результата с кнопкой «Вернуть»: она живёт дольше обычного ответа на
// нажатие, потому что её читают и по ней решают, а не просто замечают.
const DROP_LIFE = 12000;

function sayDrop(text, undo) {
  if (resultToast) resultToast.dismiss();
  resultToast = null;
  const body = el("div", "ft");
  body.append(el("b", "", text));
  const back = el("button", "btn btn-sm", "Вернуть");
  back.type = "button";
  back.addEventListener("click", (ev) => {
    ev.stopPropagation();
    back.disabled = true;
    undo();
  });
  resultToast = toast({ parts: [body, back], body, life: DROP_LIFE, cls: "res" });
}

// Слагаемые ранга по RANKING.md: имя, короткая подсказка и допустимые
// значения. Правятся по месту списком, а не полем ввода: на телефоне это
// родной барабан, и невозможного значения в списке просто нет. Сумму R и
// бакет P считает taskctl, экран их не пересчитывает.
const RANK_PARTS = [
  {
    name: "Серьёзность",
    why: "ущерб, если не делать: 75 пользоваться нельзя, 50 основной сценарий сломан, 25 заметное трение, 0 косметика",
    values: [0, 25, 50, 75],
  },
  {
    name: "Ценность",
    why: "чистая польза: 8-10 ради этого и затевается, 4-7 ощутимое улучшение, 1-3 небольшое удобство",
    values: [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10],
  },
  {
    name: "Неопределённость",
    why: "сколько разбираться до исполнения: 5 нужен спайк, 3 развилки в деталях, 1 всё ясно; стык сервер-клиент это минимум 3",
    values: [0, 1, 2, 3, 4, 5],
  },
  {
    name: "Поправка на баг",
    why: "5, если чинится дефект или регресс, а не делается новое",
    values: [0, 5],
  },
  {
    name: "Рычаг",
    why: "будущая работа: 5 разблокирует чужую, 4 ускоряет свою и агента, 2 небольшая своя польза",
    values: [0, 1, 2, 3, 4, 5],
  },
];
const COST_VALUES = ["-", "S", "M", "L", "XL"];
const TYPE_VALUES = ["task", "bug", "LLD"];

// Поправка на баг живёт у дефекта, а не у новой работы: у типа task слагаемое
// не ставится. Тот же отказ теми же словами держит ручка PATCH, клиент только
// не даёт зря сходить на сервер.
const BUG_PART_REFUSAL = "поправка на баг у типа task не ставится: по RANKING.md " +
  "она про дефект или регресс, а не про новую работу; смени тип на bug";

// Бакет P рукой не выбирается, и экран обязан это объяснять: иначе отсутствие
// списка читается как забытое поле. Объяснение висит подсказкой на самом
// бакете, надписью под рядом метаданных оно стояло указкой.
const P_HINT = "Бакет считается из суммы ранга, рукой не ставится: правьте слагаемые.";

// Что случится по кнопке остановки: сессия снимается, а состояние остаётся на
// диске. Одни и те же слова стоят на экране задачи, агента и в чате.
const STOP_TIP = "Сессия агента будет завершена, при возобновлении состояние агента " +
  "возобновится с диска.";

// Подсказка по наведению на чипе или кнопке: короткое пояснение, за которым
// экран не обязан держать отдельную надпись.
function withTip(node, text) {
  node.title = text;
  return node;
}

// Черновик экрана задачи: пока в форме есть правка, живое обновление её не
// затирает. Экран один, поэтому и черновик один.
// edit это режим правки экрана задачи: по умолчанию задача открывается на
// просмотр, а карандаш рядом с названием пускает в поля. Признак живёт вместе с
// черновиком правки и снимается сохранением.
const taskDraft = { id: "", dirty: false, seen: "", edit: false };

// Ключ узла экрана задачи в списке: по нему обновление находит нарисованное и
// сверяет отпечаток, вместо того чтобы собирать экран заново.
const TASK_PKEY = "task-page";

// Правки строки, зависимостей и файла: всё уходит в API, а тот зовёт taskctl.
// Ответ показывается словами, и удача, и отказ утилиты (кривая разбивка
// ранга, цикл зависимостей). После удачной правки экран перечитывает данные:
// порядок строк на доске выводится из ранга и мог поехать.
async function sendTaskEdit(path, method, body) {
  const r = await api(path, { method, body });
  sayResult(apiSaid(r), !r.ok);
  if (r.ok) {
    // Записанная правка обесценивает память доски, из которой собран список
    // выбора задачи: следующее открытие списка обязано показать доску после
    // записи, а не до неё.
    pickForget();
    await refresh();
  }
  // Отдаётся весь ответ, а не один признак удачи: переключатель автозапуска
  // ставит причину отказа себе в карточку, и слова эти берутся отсюда.
  return r;
}

// Слова ответа ручки одной строкой: удача, отказ и приписка утилиты. Собраны
// они в одном месте, потому что говорят ими все правки доски.
function apiSaid(r) {
  const said = r.body.message || r.body.error || "";
  return r.ok && r.body.note ? said + " (" + r.body.note + ")" : said;
}

function taskPath(project, id, tail) {
  return "/api/projects/" + encodeURIComponent(project) + "/tasks/" + encodeURIComponent(id) + (tail || "");
}

// Сохранение черновика: строка и файл задачи правятся одной формой и уезжают
// одной кнопкой. Ручек на сервере по-прежнему две (PATCH на строку, PUT на
// файл), склейка живёт здесь. Не прошла первая, вторая не идёт, а черновик
// остаётся в полях: половина сохранённой правки хуже отказа.
async function saveTaskDraft(project, id, patch, text) {
  sayResult("сохранение " + id + "...");
  const said = [];
  const call = async (path, method, body) => {
    const r = await api(path, { method, body });
    said.push(r.body.message || r.body.error || "");
    if (r.ok && r.body.note) said.push(r.body.note);
    return r.ok;
  };
  if (patch && !await call(taskPath(project, id), "PATCH", patch)) {
    sayResult(said.join("; "), true);
    return false;
  }
  if (text !== null && !await call(taskPath(project, id, "/file"), "PUT", { text })) {
    sayResult(said.join("; "), true);
    return false;
  }
  sayResult(said.join("; "));
  taskDraft.dirty = false;
  // Сохранение возвращает просмотр: правка кончилась, и держать поля открытыми
  // незачем (замечание 1 девятого круга POC).
  taskDraft.edit = false;
  await refresh();
  return true;
}

async function addDep(project, id, dep) {
  sayResult(id + " после " + dep + "...");
  return sendTaskEdit(taskPath(project, id, "/deps"), "POST", { id: dep });
}

// Переключатель автозапуска: взвод это согласие человека на то, что строка
// стартует сама, как только с неё сняты рёбра (решение 1 LLD DK-933). Ставит и
// снимает его taskctl, и он же отказывает: открытая развилка, неразобранная
// строка и состав незакрытой цели взвод не получают. Причину отказа карточка
// ставит у самого переключателя, а не только строкой результата наверху
// экрана: решение о взводе принимают здесь, тут и читают отказ.
async function setArm(project, id, on) {
  sayResult(id + (on ? ": взвод..." : ": снятие взвода..."));
  return sendTaskEdit(taskPath(project, id, "/arm"), "POST", { on });
}

async function dropDep(project, id, dep) {
  sayResult("снятие зависимости " + id + " от " + dep + "...");
  return sendTaskEdit(taskPath(project, id, "/deps/" + encodeURIComponent(dep)), "DELETE");
}

async function makeTaskFile(project, id) {
  sayResult("заведение файла задачи " + id + "...");
  return sendTaskEdit(taskPath(project, id, "/file"), "POST", {});
}

// Значение, правимое по месту: подпись и список допустимых значений. Выбор
// уходит в черновик формы, а не на сервер: сервер зовёт одна кнопка.
function pickField(label, values, cur, onPick) {
  const wrap = el("label", "pick");
  if (label) wrap.append(el("span", "pl", label));
  const sel = el("select");
  for (const v of values) {
    const opt = el("option", "", String(v));
    opt.value = String(v);
    opt.selected = String(v) === String(cur);
    sel.append(opt);
  }
  sel.addEventListener("change", () => { onPick(sel.value); });
  wrap.append(sel);
  return wrap;
}

// Список задач с поиском вместо поля ввода ID (DK-942). Поле принимало один
// номер, и знать его надо было заранее: человек шёл на доску, читал номер
// глазами, возвращался и набирал его по памяти. Список отвечает на тот же
// вопрос заголовком строки, а поиск режет доску до нескольких строк.
//
// Источник один, ручка доски: она уже лежит в памяти сервера, и своей выдачи
// для выбора задачи не нужно. Поиск идёт по номеру и заголовку прямо на
// клиенте, потому что вся доска у него в руках, а поход на сервер за каждой
// набранной буквой стоил бы подпроцесса taskctl.
const PICK_SHOW = 8;

// Доска для выбора, разобранная в плоский список строк. Память живёт на
// проект: диалог цепочки перебирает уровни, и каждый его шаг ходил бы на
// сервер заново.
let pickBoard = { project: "", rows: null };

async function pickRows(project) {
  if (pickBoard.project === project && pickBoard.rows) return pickBoard.rows;
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/board");
  if (!r.ok) throw new Error(r.body.error || ("доска не прочиталась (" + r.status + ")"));
  const rows = [];
  for (const sec of (r.body.board || {}).sections || []) {
    for (const row of sec.rows || []) rows.push(Object.assign({ sect: sec.key }, row));
  }
  pickBoard = { project, rows };
  return rows;
}

// Память доски снимается вместе с правкой: рёбра и взвод меняют сами строки, и
// список выбора обязан показывать доску после записи, а не до неё.
function pickForget() {
  pickBoard = { project: "", rows: null };
}

// Отбор строк под запрос: номер или заголовок, регистр не в счёт. Пустой
// запрос это вся доска, урезанная потолком показа: список открывается с чего-то
// видимого, а не с приглашения набрать.
function pickMatch(rows, q, skip) {
  const said = String(q || "").trim().toLowerCase();
  const out = [];
  for (const row of rows) {
    if (skip.includes(row.id)) continue;
    if (said && !(row.id.toLowerCase().includes(said) ||
      String(row.title || "").toLowerCase().includes(said))) continue;
    out.push(row);
  }
  return out;
}

// Сам список: поле поиска, строки выдачи и слово о хвосте. Выбор уходит
// вызывающему, своей ручки у списка нет: карточка зависимостей зовёт им
// dep add, диалог цепочки складывает уровень.
//
// opts.skip это номера, которых в выдаче быть не должно (сама задача и уже
// выбранные), opts.pick это что делать с выбранной строкой, opts.hint это
// подпись над полем.
function taskPick(project, opts) {
  const o = opts || {};
  const box = el("div", "tpick");
  if (o.hint) box.append(el("div", "tphint", o.hint));
  const find = el("input");
  find.placeholder = o.placeholder || "номер или слово из заголовка";
  find.setAttribute("aria-label", o.hint || "поиск задачи");
  box.append(find);
  const list = el("div", "tplist");
  box.append(list);
  const draw = (rows) => {
    list.replaceChildren();
    const choices = rows.concat((o.extra || []).filter((extra) => !rows.some((row) => row.id === extra.id)));
    const hit = pickMatch(choices, find.value, o.skip || []);
    if (!hit.length) {
      list.append(el("div", "empty", "Ничего не нашлось."));
      return;
    }
    for (const row of hit.slice(0, PICK_SHOW)) {
      const line = el("button", "tprow");
      line.type = "button";
      line.append(el("span", "id", row.id));
      line.append(withFull(el("span", "dt", row.title || ""), row.title || ""));
      if (row.sect && row.sect !== "backlog") line.append(el("span", "chip", row.sect));
      if (row.r) line.append(el("span", "tpr", String(row.r)));
      line.addEventListener("click", (ev) => {
        ev.stopPropagation();
        find.value = "";
        o.pick(row.id);
      });
      list.append(line);
    }
    if (hit.length > PICK_SHOW) {
      list.append(el("div", "tpmore", "ещё " + (hit.length - PICK_SHOW) +
        ": уточните запрос"));
    }
  };
  list.append(el("div", "empty", "Доска читается..."));
  pickRows(project).then((rows) => {
    draw(rows);
    find.addEventListener("input", () => { draw(rows); });
  }).catch((e) => {
    list.replaceChildren(el("div", "empty", String(e.message || e)));
  });
  return box;
}

// Строка соседа в карточке зависимостей. У архивной задачи (ro) кнопки «Снять»
// нет: маркер живёт на строке доски, и снимать его у закрытой задачи нечем, а
// дорога на экран соседа остаётся, ради неё карточку и открывают.
function depRow(project, id, side, dep, ro, onDrop) {
  const row = el("div", "drow");
  row.append(el("span", "id", dep.number || dep.id));
  row.append(withFull(el("span", "dt", dep.title || dep.note || ""), dep.title || dep.note || ""));
  if (dep.section) {
    row.append(el("span", "chip" + (dep.sect === "in-progress" ? " c-run" : ""), dep.section));
  }
  if (dep.r) {
    const rank = el("span", "rank");
    rank.append(el("b", "", String(dep.r)));
    row.append(rank);
  }
  if (!ro) {
    const drop = el("button", "btn btn-sm", "Снять");
    drop.addEventListener("click", (ev) => {
      ev.stopPropagation();
      // Вторая сторона это та же зависимость наоборот: снимается она у той
      // задачи, в чьём заголовке стоит маркер [после ...].
      if (onDrop) { onDrop(dep.id); return; }
      const call = side === "after" ? dropDep(project, id, dep.id) : dropDep(project, dep.id, id);
      call.catch(console.error);
    });
    row.append(drop);
  }
  row.addEventListener("click", () => { goKeepingChat(dep.route || project + "/" + dep.id); });
  return row;
}

// Карточка зависимостей в обе стороны по макету «02 Задача»: кого ждёт задача
// и кто ждёт её. Обе стороны живут на доске одним маркером [после ...],
// поэтому вторая сторона это обратный поиск, а не вторая запись. Названы они
// словами, а не «После» и «Держит»: от тех читателю приходилось достраивать,
// кто кого ждёт.
// Блок «Связи» (круг 2 POC DK-470, доработка по замечаниям): у каждой строки
// виден тип артефакта (LLD, цель, задача), у связанной задачи род связи
// (после, держит) и дата закрытия, где они есть у источника. Первым идёт LLD
// самой задачи, за ним остальные дизайны из текста, ниже задачи по номеру;
// каждая строка это дорога на форму документа или экран задачи.

// LINKS_SHOW это видимая часть длинного списка связей: у цели упоминаний
// бывают десятки, остальное разворачивает кнопка «ещё N». Хвост из одной
// строки не прячется, кнопка заняла бы столько же места.
const LINKS_SHOW = 8;

// Строка связанной задачи. Дорога у неё двоякая: у записи накопителя своей
// формы задачи нет, и ведёт она на экран черновика (тем же поворотом, каким
// уходит туда упоминание в реплике), у прочих на форму задачи. За мёртвым ID
// не стоит ничего, и дороги у него нет вовсе: клик привёл бы на отказ «нет
// строки», а связь до клика выглядела бы живой.
function linkTaskRow(project, t) {
  const row = el("div", "srow" + (t.gone ? " lgone" : " clicky"));
  row.append(el("span", "chip", t.kind || "задача"));
  const mid = el("div", "lmid");
  mid.append(el("span", "id", t.id));
  const title = t.title || t.note || "";
  mid.append(withFull(el("span", t.title ? "st" : "st lnone", title), t.id + " " + title));
  row.append(mid);
  const meta = [];
  if (t.rel) meta.push(t.rel);
  if (t.closed) meta.push("закрыта " + t.closed);
  if (meta.length) row.append(el("span", "lmeta", meta.join(", ")));
  if (!t.gone) {
    const to = t.draft ? project + "/draft/" + t.id : project + "/" + t.id;
    row.addEventListener("click", () => { goKeepingChat(to); });
  }
  return row;
}

function linksCard(project, links) {
  const card = el("div", "card dcard");
  card.append(el("div", "dhead", "Связи"));
  for (const doc of links.lld || []) {
    const row = el("div", "srow clicky");
    // Подпись у чипа одна: «LLD задачи» не влезал в колонку типа. Свой дизайн
    // от упомянутого отличают порядок (свой стоит первым) и подсказка.
    row.append(withTip(el("span", "chip", "LLD"),
      doc.own ? "LLD самой задачи" : "LLD, упомянутый в постановке"));
    row.append(withFull(el("span", "st", doc.title || doc.file), doc.title || doc.file));
    row.addEventListener("click", () => { goKeepingChat(project + "/doc/" + doc.file); });
    card.append(row);
  }
  const tasks = links.tasks || [];
  if (tasks.length) {
    const box = el("div", "lrel");
    const head = tasks.length > LINKS_SHOW + 1 ? tasks.slice(0, LINKS_SHOW) : tasks;
    for (const t of head) box.append(linkTaskRow(project, t));
    if (head.length < tasks.length) {
      const more = el("button", "lmore", "ещё " + (tasks.length - head.length));
      more.addEventListener("click", () => {
        more.remove();
        for (const t of tasks.slice(head.length)) box.append(linkTaskRow(project, t));
      });
      box.append(more);
    }
    card.append(box);
  }
  return card;
}

// Карточка зависимостей. У архивной задачи (opts.ro) она читается, а не
// правится: поля добавления нет, кнопок «Снять» нет, а на месте пустого
// «после» стоит слово сервера (opts.afterNote): закрытие снимает маркер, и
// «никого не ждёт» про закрытую задачу было бы выдумкой.
function depsCard(project, id, after, blocks, opts) {
  const o = opts || {};
  const card = el("div", "card dcard");
  let edit = !o.ro && !o.local;
  const draw = () => {
    card.replaceChildren();
    const entries = o.local ? o.local.ids.map((key) => {
      const known = (o.local.extra || []).find((dep) => dep.id === key || (dep.aliases || []).includes(key))
        || after.find((dep) => dep.id === key);
      return Object.assign({}, known || {}, { id: key });
    }) : after;
    card.append(el("div", "dhead", "Заблокировано задачами"));
    if (!entries.length) card.append(el("div", "empty", o.afterNote || "Никого не ждёт."));
    const remove = o.local ? (key) => {
      o.local.ids.splice(o.local.ids.indexOf(key), 1);
      draw(); o.local.change();
    } : null;
    for (const dep of entries) card.append(depRow(project, id, "after", dep, !edit, remove));
    if (edit) {
      card.append(taskPick(project, {
        hint: "после какой задачи делается эта",
        extra: o.local ? o.local.extra || [] : [],
        skip: [id].concat(entries.map((dep) => dep.id)),
        pick: (dep) => {
          if (o.local) { o.local.ids.push(dep); draw(); o.local.change(); }
          else addDep(project, id, dep).catch(console.error);
        },
      }));
      if (!o.local) card.append(armRow(project, id, o));
    }
    card.append(el("div", "dhead", "Блокирует выполнение задач"));
    if (!blocks.length) card.append(el("div", "empty", "Её никто не ждёт."));
    for (const dep of blocks) card.append(depRow(project, id, "blocks", dep, o.ro || Boolean(o.local)));
  };
  card.setEdit = (on) => { if (o.local) { edit = on && !o.ro; draw(); } };
  draw();
  return card;
}

// Полоса автозапуска в карточке зависимостей: сам переключатель и состояние
// взвода словами утилиты. Состояние приезжает полем arm ответа ручки задачи
// (`taskctl dep list --json`), и своего счёта у экрана нет.
//
// Строка вне Backlog переключателя не носит: взводится только очередь, и
// обещать согласие на старт уже начатой строке было бы обманом. Причина стоит
// на месте переключателя, иначе пустое место читается поломкой.
function armRow(project, id, opts) {
  const o = opts || {};
  const box = el("div", "darm");
  if (o.sect && o.sect !== "backlog") {
    box.append(el("div", "empty", "Автозапуск ставится строке очереди: " +
      "взвод это согласие на старт, а эта уже начата."));
    return box;
  }
  const wrap = el("label", "dtgl");
  const inp = el("input");
  inp.type = "checkbox";
  inp.checked = Boolean(o.armed);
  wrap.append(inp);
  wrap.append(el("span", "", "Автозапуск"));
  withTip(wrap, "Взвод: строка стартует сама, как только с неё сняты все рёбра " +
    "«после». Поднимает её обход ждущих, человек в окне не нужен.");
  // Причина отказа ложится под переключателем и занимает всю ширину полосы.
  const bad = el("div", "darmbad");
  bad.hidden = true;
  inp.addEventListener("change", () => {
    // Кнопка гаснет до ответа: второе нажатие по пути уходило бы вторым
    // запросом.
    inp.disabled = true;
    const want = inp.checked;
    setArm(project, id, want).then((r) => {
      if (r && !r.ok) {
        // Отказ возвращает переключатель в прежнее положение: взвода не
        // случилось, и галочка о нём врала бы до следующего обновления.
        inp.checked = !want;
        bad.textContent = r.body.error || "взвод не прошёл";
        bad.hidden = false;
        return;
      }
      bad.hidden = true;
    }).catch(console.error).finally(() => { inp.disabled = false; });
  });
  box.append(wrap);
  const arm = o.arm;
  if (arm && arm.note) {
    box.append(withTip(el("span", "chip" + ((ARM_CHIP[arm.state] || {}).cls || ""), arm.note),
      arm.note));
  }
  // Цепочка собирается от этой строки: она встаёт первым «после», а уровни
  // человек набирает в диалоге. Дорога сюда вторая, первая с самой доски.
  const chain = el("button", "btn btn-sm", "Цепочка после этой");
  chain.type = "button";
  withTip(chain, "Собрать цепочку задач уровнями: каждый следующий уровень " +
    "ждёт предыдущий и взводится.");
  chain.addEventListener("click", (ev) => {
    ev.stopPropagation();
    chainOpen(project, [id]);
  });
  box.append(chain);
  box.append(bad);
  return box;
}

// Диалог цепочки (DK-942). Просьба «после DK-A сделай DK-B и DK-C, потом DK-D»
// это четыре ребра и три взвода, и поштучно человек ставил их шестью заходами
// на экран задачи. Диалог собирает ту же цепочку одним вызовом `taskctl chain`:
// уровни набираются списком задач, план приходит предпросмотром, запись идёт
// одним коммитом доски.
//
// Уровни нумеруются с единицы, как их печатает утилита. Строка уровня N
// получает ребро на каждую строку уровня N-1 и взвод, первый уровень встаёт
// после того, что выбрано в «после». Пустое «после» тоже законно: первый
// уровень тогда идёт без рёбер, с одним взводом, и стартует ближайшим обходом
// ждущих.
let chainLens = null;

// CHAIN_WAIT это задержка предпросмотра. Каждый показ плана это подпроцесс
// taskctl, и гонять его на каждое нажатие незачем: человек добавляет задачи
// очередями.
const CHAIN_WAIT = 250;

function chainOpen(project, after) {
  chainShut();
  const state = { after: (after || []).slice(), levels: [[]] };
  const box = el("div", "chainlens");
  box.setAttribute("role", "dialog");
  box.setAttribute("aria-label", "цепочка задач " + project);
  const card = el("div", "chainbox");
  const head = el("div", "chainhead");
  head.append(el("b", "", "Цепочка задач"));
  const shut = el("button", "chainx");
  shut.type = "button";
  shut.append(icon("close"));
  shut.setAttribute("aria-label", "Закрыть");
  shut.addEventListener("click", (ev) => {
    ev.stopPropagation();
    chainShut();
  });
  head.append(shut);
  card.append(head);
  const body = el("div", "chainbody");
  card.append(body);
  const plan = el("div", "chainplan");
  card.append(plan);
  const foot = el("div", "chainfoot");
  const write = el("button", "btn btn-acc", "Записать");
  write.type = "button";
  // До первого плана кнопка погашена: пустая цепочка ушла бы на сервер и
  // вернулась его отказом, а человек читал бы отказ вместо плана.
  write.disabled = true;
  foot.append(write);
  card.append(foot);
  box.append(card);
  // Нажатие внутри карточки диалог не закрывает, мимо карточки закрывает: тот
  // же уговор, что у разворота снимка.
  card.addEventListener("click", (ev) => { ev.stopPropagation(); });
  box.addEventListener("click", () => { chainShut(); });

  let timer = 0;
  const preview = () => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => {
      timer = 0;
      chainPreview(project, state, plan, write);
    }, CHAIN_WAIT);
  };
  const draw = () => {
    body.replaceChildren();
    body.append(chainPart(project, state, "после", state.after, null, draw, preview));
    state.levels.forEach((level, i) => {
      body.append(chainPart(project, state, "уровень " + (i + 1), level, i, draw, preview));
    });
    const more = el("button", "chainadd", "+ уровень");
    more.type = "button";
    withTip(more, "Строки нового уровня ждут весь предыдущий уровень.");
    more.addEventListener("click", (ev) => {
      ev.stopPropagation();
      state.levels.push([]);
      draw();
      preview();
    });
    body.append(more);
    preview();
  };
  write.addEventListener("click", (ev) => {
    ev.stopPropagation();
    write.disabled = true;
    chainWrite(project, state).catch(console.error).finally(() => { write.disabled = false; });
  });
  draw();
  chainLens = box;
  document.body.append(box);
  document.addEventListener("keydown", chainKey);
}

// Кусок диалога: одно место цепочки со своими задачами и списком выбора. Место
// это «после» либо уровень, и различаются они одним, номером уровня: у «после»
// его нет.
function chainPart(project, state, label, ids, level, draw, preview) {
  const part = el("div", "chainpart");
  const top = el("div", "chaintop");
  top.append(el("span", "chainlbl", label));
  // Лишний уровень убирается целиком: набранное в нём человек видит и решает
  // сам. Последний уровень не убирается, без него цепочки нет.
  if (level !== null && state.levels.length > 1) {
    const drop = el("button", "chaindrop", "убрать");
    drop.type = "button";
    drop.addEventListener("click", (ev) => {
      ev.stopPropagation();
      state.levels.splice(level, 1);
      draw();
      preview();
    });
    top.append(drop);
  }
  part.append(top);
  const box = el("div", "chainids");
  for (const id of ids) {
    const chip = el("span", "chip");
    chip.append(el("span", "", id));
    const off = el("button", "chipx");
    off.type = "button";
    off.append(icon("close"));
    off.setAttribute("aria-label", "убрать " + id);
    off.addEventListener("click", (ev) => {
      ev.stopPropagation();
      ids.splice(ids.indexOf(id), 1);
      draw();
      preview();
    });
    chip.append(off);
    box.append(chip);
  }
  if (!ids.length) {
    box.append(el("span", "empty", level === null
      ? "Ребра нет: первый уровень стартует ближайшим обходом."
      : "Пусто: выберите задачу ниже."));
  }
  part.append(box);
  part.append(taskPick(project, {
    skip: chainTaken(state),
    placeholder: "номер или слово из заголовка",
    pick: (id) => {
      ids.push(id);
      draw();
      preview();
    },
  }));
  return part;
}

// Всё, что в цепочке уже занято: одна задача не стоит на двух уровнях и не
// бывает разом предпосылкой и звеном.
function chainTaken(state) {
  const out = state.after.slice();
  for (const level of state.levels) {
    for (const id of level) out.push(id);
  }
  return out;
}

// Предпросмотр: план уровнями, как его печатает `chain --dry-run`. Слова тут
// целиком утилитины, включая отказ: цикл зависимостей и отказ взвода человек
// читает до записи, а не после.
async function chainPreview(project, state, plan, write) {
  const levels = state.levels.filter((level) => level.length);
  if (levels.length !== state.levels.length || !levels.length) {
    plan.replaceChildren(el("div", "empty", "Наберите уровни: план покажется сам."));
    write.disabled = true;
    return;
  }
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/chain",
    { method: "POST", body: { after: state.after, levels, dry_run: true } });
  plan.replaceChildren();
  if (!r.ok) {
    plan.append(el("div", "chainbad", r.body.error || ("предпросмотр не прошёл (" + r.status + ")")));
    write.disabled = true;
    return;
  }
  for (const line of r.body.plan || []) plan.append(el("div", "chainline", line));
  write.disabled = false;
}

async function chainWrite(project, state) {
  const levels = state.levels.filter((level) => level.length);
  sayResult("цепочка на " + levels.length + " " +
    plural(levels.length, "уровень", "уровня", "уровней") + "...");
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/chain",
    { method: "POST", body: { after: state.after, levels, dry_run: false } });
  sayResult(apiSaid(r), !r.ok);
  if (!r.ok) return;
  // Записанная цепочка обесценивает и память доски, и нарисованный список:
  // рёбра со взводом видно на самих строках.
  pickForget();
  chainShut();
  await refresh();
}

function chainKey(ev) {
  if (ev.key === "Escape") chainShut();
}

function chainShut() {
  const box = chainLens;
  chainLens = null;
  document.removeEventListener("keydown", chainKey);
  if (!box) return;
  if (box.parentElement && box.parentElement.removeChild) box.parentElement.removeChild(box);
  else if (document.body.removeChild) document.body.removeChild(box);
}

// Панель файла задачи: текст правится прямо в поле, своей кнопки сохранения у
// панели нет, она одна на всю форму. Файл кладёт сам add вместе со строкой, и
// кнопка «Завести файл» достаётся только дыре: строке до рубежа либо файлу,
// снятому руками (taskctl file заодно чинит ссылку в строке доски).
// Служебные разделы файла задачи. Файл разрастается ходом работ (у DK-397
// журнал с итогом и вклейками занимали почти половину из 655 строк), и на
// форме такие разделы сворачиваются строками-аккордеонами. Список имён живёт
// одним местом: точные имена плюс префикс вклеек черновиков. Хранение не
// трогается, сворачивает только просмотр, правка видит файл целиком.
const FOLD_SECTIONS = ["Журнал", "Ход работы", "Итог", "Входящие", "Грумминг"];
const FOLD_SECTION_PREFIX = "Из черновика";

function foldSection(name) {
  const said = String(name || "").trim();
  return FOLD_SECTIONS.includes(said) || said.startsWith(FOLD_SECTION_PREFIX);
}

// Первая строка файла задачи это «# DK-1119: заголовок», и на экране она
// стояла второй копией заголовка сразу под шапкой формы (замечание 7 приёмки).
// В просмотре она не печатается, в правке текст остаётся целым: файл на диске
// свой заголовок держит, и правят его там же.
function mdDropTitle(text) {
  const lines = String(text || "").split("\n");
  let at = 0;
  while (at < lines.length && !lines[at].trim()) at++;
  if (at >= lines.length || !/^#\s+\S/.test(lines[at])) return String(text || "");
  lines.splice(0, at + 1);
  while (lines.length && !lines[0].trim()) lines.shift();
  return lines.join("\n");
}

// Разрез файла на разделы по заголовкам второго уровня: шапка до первого
// «## » остаётся куском без имени и не сворачивается никогда.
function mdSections(text) {
  const out = [];
  let cur = { name: "", lines: [] };
  for (const ln of String(text || "").split("\n")) {
    const m = /^##\s+(.+?)\s*$/.exec(ln);
    if (m) {
      if (cur.lines.length) out.push(cur);
      cur = { name: m[1], lines: [] };
    }
    cur.lines.push(ln);
  }
  if (cur.lines.length) out.push(cur);
  return out;
}

// Объём раздела словами: по нему видно, что прячется за свёрнутой строкой.
function lineWord(n) {
  const t = n % 10;
  const h = n % 100;
  if (t === 1 && h !== 11) return n + " строка";
  if (t >= 2 && t <= 4 && (h < 12 || h > 14)) return n + " строки";
  return n + " строк";
}

// Просмотр файла по разделам: постановка развёрнута, служебное свёрнуто до
// строки с именем и объёмом, разворот по клику. Незнакомый раздел по
// умолчанию развёрнут: свёртка не должна прятать неизвестное молча. Тело
// свёрнутого рендерится лениво, первым разворотом: журнал в полторы сотни
// строк не стоит разметки, пока на него не смотрят.
function mdRenderSections(text, project) {
  const box = el("div", "fsecs");
  let plain = [];
  const flushPlain = () => {
    if (!plain.length) return;
    box.append(mdRender(plain.join("\n"), project));
    plain = [];
  };
  for (const sec of mdSections(text)) {
    if (!sec.name || !foldSection(sec.name)) {
      plain = plain.concat(sec.lines);
      continue;
    }
    flushPlain();
    const fold = el("div", "ffold fold");
    const top = foldHead(sec.name, lineWord(sec.lines.length));
    const car = foldCar();
    top.append(car);
    const bodyEl = el("div", "ffoldb");
    bodyEl.hidden = true;
    let drawn = false;
    top.addEventListener("click", () => {
      if (!drawn) {
        bodyEl.append(mdRender(sec.lines.join("\n"), project));
        drawn = true;
      }
      bodyEl.hidden = !bodyEl.hidden;
      car.set(!bodyEl.hidden);
      fold.classList.toggle("open", !bodyEl.hidden);
    });
    fold.append(top, bodyEl);
    box.append(fold);
  }
  flushPlain();
  return box;
}

function formContentBlock(caption, kind) {
  const block = el("fieldset", "dfield draft-block " + kind);
  block.append(el("legend", "", caption));
  const body = el("div", "draft-block-body");
  block.append(body);
  return { block, body };
}


// Блок постановки: по умолчанию просмотр разметки, правка по карандашу
// (замечание 1 девятого круга POC). Сырой текст в поле ввода читается хуже
// собранного: постановка длинная, со списками и таблицами, и глазами её берут
// куда чаще, чем правят. Разметчик свой, тот же, что в ленте: внешних скриптов
// CSP дашборда не пускает, а тащить библиотеку ради шести правил незачем.
// Текст в дерево кладётся только узлами (createTextNode), никакого innerHTML,
// поэтому угловые скобки из постановки остаются текстом и разметкой не станут.

function filePanel(project, id, detail, form, touch, edit, canMake, caption) {
  const content = caption ? formContentBlock(caption, "draft-description fpanel") : null;
  const card = content ? content.block : el("div", "card fpanel");
  const head = el("div", "fhead");
  // Путь файла постановки в шапке блока не нужен: человек читает описание, а
  // не разбирается, где оно лежит (замечание 12). Шапка остаётся ради кнопки
  // «Завести файл» у задачи без постановки.
  head.append(el("span", "gap"));
  const body = content ? content.body : el("div", "fbody");
  body.classList.add("fbody");
  if (!content) card.append(body);
  // Шапка встаёт в разметку только с живой кнопкой: после переезда карандаша,
  // чтения и действий в командную панель у задачи с файлом в ней не осталось
  // ничего, и над описанием стояла пустая полоса с разделителем. Прятать её
  // стилями нельзя, рамка с отступами осталась бы на экране, поэтому узла
  // просто нет (та же мера, что у полосы действий).
  const placeHead = () => {
    const live = Array.from(head.children).some(
      (n) => !n.hidden && !String(n.className || "").split(" ").includes("gap"));
    if (!live) head.remove();
    else if (!head.parentNode) card.prepend(head);
  };
  placeHead();

  if (!detail.file) {
    // Дыра чинится только у строки доски: у записи накопителя пропавший файл
    // это след груминга, и заводить его заново нечем.
    if (canMake) {
      const make = el("button", "btn btn-sm", "Завести файл");
      make.addEventListener("click", () => { makeTaskFile(project, id).catch(console.error); });
      head.append(make);
      placeHead();
    }
    if (detail.doc) {
      // Ссылка строки ведёт в другой документ, обычно LLD: постановка есть,
      // и панель показывает её собранной, а не рапортует о дыре. Правится
      // такой документ на своей форме, файл задачи заводится той же кнопкой.
      const view = el("div", "fview");
      view.dataset.file = "docs/" + detail.doc;
      view.replaceChildren(mdRender(detail.docText || "", project));
      body.append(view);
    } else {
      body.append(el("div", "empty", detail.note || "файла задачи нет"));
    }
    return card;
  }
  // Разворот стал режимом чтения задачи, и кнопка его переехала к карандашу в
  // строку статуса: два переключателя вида стоят рядом, а не по разным углам
  // экрана (замечание 2). Сама ручка отдаётся наружу, кнопку рисует экран.
  // Пара к ней живёт тут: развёрнутая постановка накрывает собой всю страницу
  // вместе со строкой статуса, и включённый режим чтения выключать было нечем
  // (замечание 6 четырнадцатого круга POC). Кнопка стоит в углу самой
  // постановки и видна только в режиме чтения.
  const out = el("button", "fwide");
  out.hidden = true;
  out.title = "Выйти из режима чтения";
  out.setAttribute("aria-label", out.title);
  out.append(icon("close"));
  out.addEventListener("click", () => { if (card.onWideOff) card.onWideOff(); });
  head.append(out);
  card.onWideOff = null;
  card.setWide = (on) => {
    card.classList.toggle("wide", on);
    out.hidden = !on;
    placeHead();
  };

  const ta = el("textarea");
  ta.value = form.text;
  ta.setAttribute("aria-label", "текст файла задачи " + id);
  ta.addEventListener("input", () => { form.text = ta.value; touch(); });
  // Просмотр: из этого блока берётся выделение, которое уезжает агенту
  // контекстом, поэтому у него свой класс и свой признак файла.
  const view = el("div", "fview");
  view.dataset.file = detail.file || "docs/tasks/" + id + ".md";
  const paint = () => {
    if (String(form.text || "").trim()) view.replaceChildren(mdRenderSections(mdDropTitle(form.text), project));
    else view.replaceChildren(el("div", "empty", detail.note || "файл задачи пуст"));
  };
  paint();
  body.append(view, ta);
  // Переключение режима идёт по месту, а не перерисовкой экрана: перерисовка
  // над тронутой формой запрещена (она стёрла бы несохранённое), и карандаш на
  // ней молчал бы вовсе, что неотличимо от сломанной кнопки. Заодно так видно
  // несохранённую правку: просмотр собирается из формы, а не из того, что
  // лежит на диске.
  card.setEdit = (on) => {
    view.hidden = on;
    ta.hidden = !on;
    if (!on) paint();
  };
  card.setEdit(Boolean(edit));
  return card;
}

// Слепок показанного: по нему видно, что строка или файл уехали под руками.
// Сравнивается ровно то, что нарисовано на экране.
function taskSeen(detail) {
  const row = detail.row || {};
  return JSON.stringify([row.title, row.type, row.cost, row.p, row.r, row.r_parts,
    row.adjustments || null, row.section, row.fail, row.block, row.notes, row.moved, detail.text || "", detail.file || "",
    detail.doc || ""]);
}

// Пометка «задача обновилась»: живое обновление при открытой правке молчаливо
// подменяло значения полей, и это признано дефектом на пользовательской
// проверке. Свежие данные ждут кнопки, ввод остаётся на месте.
function taskStale(project, works, id) {
  if (document.getElementById("tstale")) return;
  const box = el("div", "tstale");
  box.id = "tstale";
  box.append(el("span", "", "задача обновилась, перечитать"));
  const btn = el("button", "btn btn-sm", "Перечитать");
  btn.addEventListener("click", () => {
    // Перечитывает рука: правка в форме при этом теряется, и решает это
    // пользователь, а не таймер фокуса.
    taskDraft.dirty = false;
    renderTask(project, works, id).catch(console.error);
  });
  box.append(btn);
  document.getElementById("groups").prepend(box);
}

// Рубеж формы, тот же, что у ручки: поправка на баг не про новую работу, а
// пустой текст затёр бы постановку. Отказ виден до похода на сервер.
function draftRefusal(form, text) {
  if (form.type === "task" && Number(form.parts[3]) === 5) return BUG_PART_REFUSAL;
  if (text !== null && !text.trim()) return "пустой текст затёр бы постановку файла задачи";
  if (!form.title.trim()) return "заголовок задачи пустым не бывает";
  return "";
}

// Экран задачи по макету DK-216 («02 Задача»): шапка со строкой доски,
// карточка действия, ранг со слагаемыми и зависимости в обе стороны. Строку
// правит taskctl на стороне сервера, поэтому правится ровно то, что есть в
// строке: заголовок, тип, слагаемые ранга и цена; порядок строк выводится из
// ранга, перетаскивания мимо ранга нет.
// Заказ агенту дословно, той же строкой, что унесёт headless-сессии runPrompt
// на сервере (row.order). Подсказка кнопки читает готовое поле, а не
// пересказывает его ветвление вторым разбором на клиенте: второй разбор рано
// или поздно разошёлся бы с настоящим заказом (DK-286). Проверенная строка с
// пользовательской приёмкой закрывается прямо с экрана командой taskctl, без
// сессии агента, и у неё нет заказа вовсе (closeFromCheck).
function orderHint(order, accept, sect, id, isGoal) {
  if (sect === "check" && accept === "user") {
    return "Закроется командой taskctl close, без сессии агента: приёмка пользовательская, " +
      "человек уже принял работу глазами.";
  }
  if (!order) return "";
  // У цели ступень чата поднимает сессию goal-<ID>, у задачи конвейер встаёт в
  // task-<ID> (DK-1009). Имя тут не украшение: по нему человек находит окно.
  if (isGoal) return "Сессия цели получит заказ «" + order + "» в tmux-сессии goal-" + id + ".";
  return "Конвейер получит заказ «" + order + "» в tmux-сессии task-" + id + ".";
}

// Надписи под полосой действий больше нет вовсе. Она пересказывала устройство
// («конвейер получит заказ в tmux-сессии task-DK-452, поедет на такую-то
// подписку») там, где человек жмёт кнопку с понятной подписью, и стояла
// плашкой в самом начале экрана (замечание пользователя). Заказ и подписка
// никуда не делись: заказ остался подсказкой самой кнопки, а подписку
// называет её выпадашка.

// Полоса действий задачи: у живой работы её экран и стоп, у стоящей действие
// по статусу строки теми же словами, что и на доске. Собрана отдельной
// функцией, а не внутри экрана: тексты действий держат тесты, и смотреть им
// на весь renderTask ради одной полосы незачем.
// Кнопка полосы действий: значок и слово рядом. На телефоне слово прячут
// стили, и полоса становится рядом значков под палец, поэтому подпись уезжает
// ещё и в aria-label, иначе с телефона кнопка остаётся без имени.
function barBtn(cls, label, ico) {
  const btn = el("button", cls);
  const lb = el("span", "lb", label);
  btn.append(icon(ico), lb);
  btn.setAttribute("aria-label", label);
  // Подпись правится по месту: на форме заведения она меняется переключателем,
  // а пересобранная кнопка теряла бы обработчик вместе с погашенным видом.
  btn.rename = (name) => {
    lb.textContent = name;
    btn.setAttribute("aria-label", name);
  };
  return btn;
}

// Продолжение работы задачи: сервер сам решает, будить живой разговор каналом
// или поднимать резюм, а не нашедший разговора откатывается на прежний запуск
// конвейера. Экран после удачи остаётся на месте, а кнопка чата задачи
// помечается активностью.
async function continueTask(project, id, effort) {
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/tasks/" + encodeURIComponent(id) + "/continue",
    { method: "POST", body: effort ? { effort } : {} });
  if (!r.ok) {
    sayResult(r.body.error || "продолжить не вышло", true);
    return "";
  }
  // Сервер сам решил, что делать: разбудил живую сессию, поднял резюм или
  // завёл первый чат. Экрану остаётся сказать это словами и пометить, что у
  // задачи пошла активность: панель тут не открывается по той же причине, что
  // и на запуске, разговор человека этим переходом рвался бы.
  if (r.body.message) sayResult(r.body.message);
  markRunLive(project, id, r.body.session || "");
  await refresh();
  // Ручная глубина тратится теми дорогами, что подняли чат: слово way даёт
  // вызывающему понять, доехал ли выбор до агента.
  return String(r.body.way || "");
}

// Передача основного чата записи новому диспетчеру: строка передачи пишется
// в журнал назначений до заказа стопа, уходящей голове заказывается стоп, и
// на освободившемся имени окна поднимается новый носитель. Реплики, вошедшие
// в передачу, ждут во входе записи и доезжают новому диспетчеру.
async function handoverTask(project, id) {
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/tasks/" + encodeURIComponent(id) + "/handover", { method: "POST", body: {} });
  if (!r.ok) {
    sayResult(r.body.error || "передать не вышло", true);
    return;
  }
  if (r.body.message) sayResult(r.body.message);
  markRunLive(project, id, r.body.session || "");
  await refresh();
}

// Дожим контроля (DK-1470): кнопка у просроченного контроля поднимает
// инспектора тем же отбором, что тик сторожка, не дожидаясь окна тика. Инспектор
// кладёт риски срыва черновиком и собирает напоминание исполнителю, строку
// доски кнопка не двигает.
async function pressTask(project, id) {
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/tasks/" + encodeURIComponent(id) + "/press", { method: "POST", body: {} });
  if (!r.ok) {
    sayResult(r.body.error || "дожать не вышло", true);
    return;
  }
  if (r.body.message) sayResult(r.body.message);
  markRunLive(project, id, r.body.session || "");
  await refresh();
}

// Полоса собирается по самой строке, а не по списку работ: признаки идущего
// хода приезжают со строкой и с формы, и с доски (tasks.go, handleTask), и
// кнопку тут выбирает то же правило, что в строке доски.
function taskActions(project, id, row) {
  const out = [];
  const isGoal = /^Цель:/.test(row.title);
  // Дожим контроля (DK-1470): у просроченного контроля кнопка стоит при любом
  // состоянии работы строки, дожим и есть разговор с идущей работой, а не второй
  // исполнитель рядом с первым.
  if (!isGoal && controlOverdue(row)) {
    const press = barBtn("btn", "Дожать", "i-pulse");
    withTip(press, "Поднять инспектора контроля: риски срыва лягут черновиком, " +
      "исполнителю уйдёт напоминание");
    press.addEventListener("click", () => {
      press.disabled = true;
      pressTask(project, id).catch(console.error).finally(() => { press.disabled = false; });
    });
    out.push(press);
  }
  // Входа в разговор с экрана задачи больше нет (POC ветки poc-chat): окно
  // чатов открывает один значок в шапке дашборда, и открытое с задачи оно
  // фильтрует список по ней. Кнопка рядом с действиями строки заводила ещё
  // одну дорогу в то же место и путала разговор с работой.
  // Кнопку выбирает то же правило, что в строке доски, rowActionKind. Свой
  // список условий тут уже расходился со списком задач, и человек читал два
  // экрана одной задачи как два разных ответа.
  const label = actionLabel(row.sect);
  const kind = rowActionKind(row);
  if (kind === "stop") {
    // Передача уводит работу к новому диспетчеру без потери реплик: прежней
    // голове заказывается стоп, а вошедшая в передачу реплика ждёт во входе
    // записи. Стоит рядом со стопом: это единственная полоса, где человек
    // видит идущую работу записи, и стоп рядом зовёт ту же мысль.
    if (!isGoal) {
      const pass = barBtn("btn", "Передать", "i-pick");
      withTip(pass, "Передать работу новому диспетчеру: прежней голове заказывается стоп, реплики ждут во входе записи");
      pass.addEventListener("click", () => {
        pass.disabled = true;
        handoverTask(project, id).catch(console.error).finally(() => { pass.disabled = false; });
      });
      out.push(pass);
    }
    // Кнопка тут значком, без подписи, как та же кнопка в списке задач
    // (rowAction). Подпись рядом с иконкой на форме была лишним расхождением
    // во внешнем виде одной и той же остановки (приёмка 2026-09-05).
    const stop = el("button", "btn btn-danger btn-ico rstop");
    stop.append(icon("i-stop"));
    stop.setAttribute("aria-label", "Стоп");
    // Последствия остановки живут подсказкой на самой кнопке: надписью рядом
    // они стояли указкой над всей полосой.
    withTip(stop, STOP_TIP);
    stop.addEventListener("click", () => { stopRun(project, id).catch(console.error); });
    out.push(stop);
    return out;
  }
  // Ход идёт, но сессия не наша: снимать нечем, а вводная продолжения уехала бы
  // в живой ход посторонней сессии. Кнопка стоит погашенной с причиной, как в
  // списке: прежде полоса тут пустела, и форма не говорила о чужом ходе вовсе.
  // Подписи «ведёт другая сессия» рядом с ней нет: она врала про чужую машину
  // (замечание пользователя).
  if (kind === "busy") {
    const wait = barBtn("btn", label, "i-play");
    wait.disabled = true;
    out.push(withTip(wait, busyTip(label)));
    return out;
  }
  // За строкой есть наш разговор, и продолжение идёт в него, а не конвейером.
  // Кнопка эта была снята с формы ради кнопки продолжения в панели разговора
  // (замечание 10 второго круга), и расчёт на панель не сошёлся: полоса
  // действий пустела целиком, а дороги от пустого места до панели нет ни
  // подсказкой, ни намёком (третья приёмка). Панельная кнопка осталась на
  // своём месте, второй дорогой к тому же ходу.
  if (kind === "resume") {
    const go = barBtn("btn btn-acc", label, "i-play");
    go.addEventListener("click", () => {
      go.disabled = true;
      continueTask(project, id).catch(console.error).finally(() => { go.disabled = false; });
    });
    out.push(withTip(go, resumeTip(label)));
    return out;
  }
  // Плашки про ненайденного исполнителя тут больше нет. Форму она портила
  // целым абзацем, а говорила неправду: человек вёл задачу из дашборда и
  // читал, что работа идёт где-то ещё (решение пользователя). Запуск такой
  // строке возвращён: живой работы за ней нет, и второму исполнителю взяться
  // неоткуда.
  if (kind === "held") {
    // Заблокированную маркером задачу конвейер брать не должен: кнопка стоит
    // погашенной с причиной, а не пропадает с полосы.
    const wait = barBtn("btn", label, "i-play");
    wait.disabled = true;
    // Чего ждёт задача, сказано подсказкой кнопки и карточкой зависимостей
    // ниже. Третьей строкой то же самое стояло плашкой поперёк экрана.
    out.push(withTip(wait, "сначала " + row.held_by.join(", ")));
    return out;
  }
  // Удачный запуск ведёт на экран этой работы: до DK-286 нажатие оставляло
  // человека на прежнем месте, а работа уходила в tmux-сессию незримо.
  // Проверенная строка с пользовательской приёмкой закрывается тут же, без
  // сессии агента, и вести после неё некуда.
  const closesWithoutSession = row.sect === "check" && row.accept === "user";
  const afterOk = closesWithoutSession ? "" : project + "/" + id;
  const pin = checkPin(row);
  // Выбор яруса тот же, что и у строки списка: экран задачи и доска не должны
  // предлагать разное.
  // Подсказка строки Check говорит, что закрытие идёт следом за проверкой: из
  // подписи кнопки это слово ушло ради ширины, и сказать о нём должно место
  // рядом. Спрашивается она по секции, а не по прикреплённой подписке: без
  // подписок на машине приколоть нечего, а закрывать строку всё равно закроют.
  const intent = mixedCheckIntent(row.sect, row.accept);
  const run = intent ? (harness, tier, _mode, effort) => startRun(project, id, harness, afterOk, tier, effort, intent) : null;
  out.push(runControl(project, id, (name) => barBtn("btn btn-acc", name, "i-play"), label, isGoal,
    [row.sect === "check" ? checkTip(row) : orderHint(row.order, row.accept, row.sect, id, isGoal),
      talkWarn(row)].filter(Boolean).join(" "),
    afterOk, pin, run,
    isGoal ? { list: harnessTiers(), now: RUN_TIER }
      : { list: [TIER_VERDICT].concat(harnessTiers()), now: TIER_VERDICT, auto: true }));
  return out;
}

// Состав цели сабтасками (макет «06 Цель»). Источник это раздел «Задачи цели»
// файла цели плюс строки доски и архива, всё это сводит сервер. Живые задачи
// стоят сверху, закрытые свёрнуты в одну строку: у долгой цели их набирается
// больше, чем помещается на экран, а смотрят в состав ради того, что ещё не
// сделано.
const SECT_CHIP = {
  "in-progress": "c-run",
  check: "c-check",
  blocked: "c-block",
  archive: "c-check",
};

const MONTHS_SHORT = ["янв", "фев", "мар", "апр", "мая", "июн",
  "июл", "авг", "сен", "окт", "ноя", "дек"];

// Дата закрытия днём и месяцем: год в строке состава занимает место, а
// закрытая на этой неделе задача от закрытой в прошлом году отличается днём.
function shortDate(iso) {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso || "");
  if (!m) return iso || "";
  return String(Number(m[3])) + " " + MONTHS_SHORT[Number(m[2]) - 1];
}

function goalTaskRow(project, task) {
  // Открывается строка нажатием, и курсор об этом говорит: класс clicky несёт
  // указатель и подсветку, без него строка ловила клик, а под мышью выглядела
  // текстом (замечание пользователя). Закрытая задача уехала в архив, экрана у
  // неё нет, и указателя тоже.
  const opens = task.draft || (!task.done && task.section);
  const row = el("div", "srow" + (task.done ? " done" : "") + (opens ? " clicky" : ""));
  row.append(el("span", "id", task.id));
  // Заголовок берётся со строки доски или из архива, а судьба из нарезки
  // остаётся под ним подсказкой: строка доски говорит, что это за задача, а
  // нарезка, зачем она цели.
  const st = el("span", "st", task.title || task.fate || "");
  // Полный заголовок и судьба задачи в цели идут одной подсказкой: строка
  // режется кромкой, и без заголовка целиком подсказка объясняла бы обрезок.
  const said = [task.title || task.fate || "", task.title ? task.fate : ""]
    .filter(Boolean).join(". ");
  withFull(st, said);
  row.append(st);
  const meta = el("span", "sm");
  if (task.r) meta.append(el("span", "rank", String(task.r)));
  if (task.done) {
    meta.append(el("span", "chip c-check", "закрыта " + shortDate(task.closed)));
  } else if (task.section) {
    meta.append(el("span", "chip " + (SECT_CHIP[task.sect] || ""), task.section));
  }
  // Задача, которая пока лежит записью накопителя, помечена словом, а не
  // объяснением: «черновик» это её этап, и экран записи открывается той же
  // строкой.
  if (task.draft) meta.append(el("span", "chip", "черновик"));
  if (task.note) meta.append(el("span", "stale", task.note));
  row.append(meta);
  if (opens) {
    const to = task.draft ? project + "/draft/" + task.id : project + "/" + task.id;
    row.addEventListener("click", () => { goKeepingChat(to); });
  }
  return row;
}

function goalCounts(c) {
  const parts = [];
  if (c.closed) parts.push(c.closed + " закрыто");
  if (c.running) parts.push(c.running + " в работе");
  if (c.ahead) parts.push(c.ahead + " впереди");
  return parts.join(", ");
}

async function goalComposition(project, id, into) {
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/goals/" + encodeURIComponent(id) + "/tasks");
  const card = el("div", "card comp");
  const head = el("div", "chd");
  head.append(el("b", "", "Задачи цели"));
  if (!r.ok) {
    card.append(head, el("div", "empty", r.body.error || "состав цели не прочитался"));
    into.append(card);
    return;
  }
  const tasks = r.body.tasks || [];
  const counts = r.body.counts || {};
  head.append(el("span", "cnt", goalCounts(counts)));
  const bar = el("div", "prog");
  const total = counts.total || 0;
  for (const [n, cls] of [[counts.closed, "done"], [counts.running, "run"]]) {
    const seg = el("i", cls);
    seg.style.width = (total ? Math.round((n || 0) * 100 / total) : 0) + "%";
    bar.append(seg);
  }
  head.append(bar, el("span", "gap"));
  head.append(el("span", "stale", "нарезка из " + (r.body.file || "файла цели")));
  card.append(head);
  // Пустота различима: сервер называет её словами, и они честнее пустой
  // карточки, из которой не видно, нарезана цель или файл её не найден.
  if (r.body.note) {
    card.append(el("div", "empty", r.body.note));
    into.append(card);
    return;
  }
  const live = tasks.filter((t) => !t.done);
  const done = tasks.filter((t) => t.done);
  for (const task of live) card.append(goalTaskRow(project, task));
  if (done.length) {
    const fold = el("div", "more", "Ещё " + done.length + " " +
      plural(done.length, "закрытая задача", "закрытые задачи", "закрытых задач"));
    const box = el("div", "");
    box.hidden = true;
    for (const task of done) box.append(goalTaskRow(project, task));
    fold.addEventListener("click", () => {
      box.hidden = !box.hidden;
      fold.textContent = box.hidden
        ? "Ещё " + done.length + " " + plural(done.length, "закрытая задача", "закрытые задачи", "закрытых задач")
        : "Свернуть закрытые";
    });
    card.append(fold, box);
  }
  into.append(card);
}

// Одна форма на три экрана: задачу, черновик и заведение. Разметка у них общая
// (крошки, шапка с номером и заголовком, строка статуса с кнопками режимов,
// полоса действий, ранг, описание и зависимости), а расходятся они тем, какие
// блоки включены и что делает кнопка действия. Порознь эти три отрисовки
// разъезжались отступами и кнопками, и правка одной до двух других не доходила.
//
// cfg.has перечисляет включённые блоки, cfg.chips и cfg.actions приносят
// готовые пометки и кнопки экрана, cfg.check называет рубеж формы, а сохранение
// с отменой приходят обработчиками: что уезжает на сервер, знает сам экран.
function formPage(cfg) {
  const has = cfg.has || {};
  const form = cfg.form || {};
  const page = el("div", "tpage");
  const out = { page };

  const crumb = el("div", "crumb");
  (cfg.crumb || []).forEach((step, i) => {
    if (i) crumb.append(el("span", "crumb-sep", "/"));
    // Шаг без дороги это не ссылка, а подпись: последняя крошка документа несёт
    // его путь, и вести ей некуда. Прежде путь стоял припиской в шапке
    // страницы, а её больше нет.
    const back = el("span", step.go ? "crumb-back" : "crumb-here", step.text);
    if (step.go) back.addEventListener("click", step.go);
    crumb.append(back);
  });
  // Крошек может не быть вовсе (экран задачи: дорога на доску живёт названием
  // проекта в шапке): пустая строка встала бы над заголовком своим отступом.
  if (crumb.children.length) page.append(keyed(crumb, cfg.key + "-crumb"));
  for (const node of cfg.lead || []) page.append(node);

  // Шапка: крупный номер и заголовок. Полем он правится там, где лежит строкой
  // доски; у черновика заголовок это первая строка записи, и правят её в самом
  // тексте.
  const head = el("div", "thline");
  // Номер встаёт в разметку ниже, вместе с полосой чипов: на телефоне место ему
  // в панели кнопок, а на ноутбуке перед заголовком.
  const numNode = cfg.num ? el("span", "idbig", cfg.num) : null;
  let title = null;
  let titleFrame = null;
  let titleMsg = null;
  // Подгонка высоты заголовка объявлена до своего блока: у экрана без поля
  // заголовка она пуста, а смена режима зовёт её после смены рамки поля.
  let fitTitle = () => {};
  if (has.title) {
    title = el("textarea", cfg.titleLegend ? "" : ("tedit" + (cfg.titleTall ? " tbig" : "")));
    // Чтение без своего заголовка показывает смысловой fallback: пустое поле в
    // шапке читалось пропажей названия (замер QA 2026-11-06). Правка открывает
    // настоящее пустое значение, и fallback заголовком от случайного
    // сохранения не становится.
    title.value = form.title || (!cfg.edit && cfg.titleRead) || "";
    title.rows = 1;
    if (cfg.titleHint) title.placeholder = cfg.titleHint;
    title.setAttribute("aria-label", cfg.titleLabel || "заголовок задачи");
    // Высота по содержимому: заголовок в одну строку держал поле на три, и
    // место уходило в пустоту. Считается она после вставки в дерево, потому что
    // до неё scrollHeight равен нулю. Ручка живёт снаружи блока: смена режима
    // меняет рамку и паддинги поля, и высоту приходится считать заново.
    fitTitle = () => {
      title.style.height = "auto";
      // scrollHeight не включает рамку поля, а height при border-box её
      // включает: без надбавки поле всегда резало содержимое на толщину рамки
      // (замер QA 2026-11-05: clientHeight 37 при scrollHeight 39).
      const border = title.offsetHeight - title.clientHeight;
      if (title.scrollHeight) title.style.height = title.scrollHeight + border + "px";
    };
    title.addEventListener("input", () => { form.title = title.value; fitTitle(); touch(); });
    setTimeout(fitTitle, 0);
    if (cfg.titleLegend) {
      // Подпись на верхней границе рамки поля (макет DK-447): рамка отличает поле
      // от фона без отдельной строки подписи, и форма короче на строку.
      titleFrame = el("fieldset", "dfield");
      titleFrame.append(el("legend", "", cfg.titleLegend));
      titleFrame.append(title);
      head.append(titleFrame);
      // Отказ поля стоит под самой рамкой и подсвечивает её, а не полосу
      // кнопок внизу формы.
      titleMsg = el("div", "dmsg", "");
    } else {
      head.append(title);
    }
  } else {
    head.append(el("div", "tedit ro dtitle", cfg.titleText || cfg.num || ""));
  }
  page.append(keyed(head, cfg.key + "-head"));
  if (titleMsg) page.append(titleMsg);

  const chips = el("div", "tchips");
  for (const chip of cfg.chips || []) chips.append(chip);
  if (has.type) {
    out.typePick = pickField("тип", TYPE_VALUES, form.type, (v) => { form.type = v; touch(); });
    chips.append(out.typePick);
  }
  if (has.cost) {
    out.costPick = pickField("цена", COST_VALUES, form.cost, (v) => { form.cost = v; touch(); });
    chips.append(out.costPick);
  }
  for (const chip of cfg.tailChips || []) chips.append(chip);
  // Кнопки режимов прижимаются к правому краю строки статуса: там для них есть
  // свободное место, а заголовок остаётся заголовком.
  const modes = el("div", "tmodes");
  // Действия экрана стоят тут же, левее карандаша: отдельная полоса под
  // строкой статуса держала две кнопки и целую карточку под них, а команды
  // формы и без того собраны в одном углу (решение пользователя).
  const acts = el("div", "tacts");
  modes.append(acts);
  // Строка статуса бывает пустой: у документа нет ни типа, ни цены, ни пометок,
  // и одни кнопки режимов занимали целую строку экрана (замечание
  // пользователя). Тогда они уезжают в строку названия, как на форме задачи, а
  // сама строка статуса в разметку не встаёт вовсе.
  const bareChips = !chips.children.length;
  if (!bareChips && numNode && narrowScreen()) {
    // Телефон: номер уезжает влево в панель кнопок, где было пусто, а заголовок
    // встаёт под ней своей строкой во всю ширину без отступа под номер
    // (замечание 8 приёмки, вариант 3e макета). Раскладка выбирается один раз,
    // при сборке экрана: смена ширины окна на телефоне это поворот, после
    // которого экран рисуется заново.
    const numbar = el("div", "tnumbar");
    numbar.append(numNode, modes);
    head.classList.add("tnarrow");
    head.prepend(numbar);
    page.append(keyed(chips, cfg.key + "-chips"));
  } else {
    if (numNode) head.prepend(numNode);
    if (bareChips) {
      modes.classList.add("thmodes");
      head.append(modes);
    } else {
      chips.append(el("span", "gap"), modes);
      page.append(keyed(chips, cfg.key + "-chips"));
    }
  }
  out.chips = chips;

  // Блоки сразу под полосой чипов и до описания: сюда встают шапка и степпер
  // этапа задачи (DK-1119), а не в конец страницы, где сидит cfg.extra после
  // ранга, файла и зависимостей. Элемент может прийти списком, и список
  // разворачивается: прикладной узел отдельно от составного блока.
  for (const node of cfg.afterChips || []) {
    page.append(...(Array.isArray(node) ? node : [node]));
  }

  let file = null;
  let deps = null;
  let edit = Boolean(cfg.edit);
  let dressPen = () => {};
  // Блок ранга живёт в двух видах: просмотр показывает компактный текст итога
  // со слагаемыми, поля правки появляются карандашом. Ссылка ленивая: сам блок
  // собирается ниже, когда setEdit уже объявлен.
  let rankMode = () => {};
  // Правка включается карандашом: по умолчанию экран открывается на просмотр, и
  // описание собрано разметкой, а не лежит сырым текстом в поле. Режим меняется
  // по месту, а не перерисовкой: перерисовка над тронутой формой запрещена, она
  // стёрла бы несохранённое, и карандаш на ней молчал бы вовсе.
  const setEdit = (on) => {
    edit = on;
    if (title) {
      title.readOnly = !on;
      if (cfg.titleRead && !String(form.title || "").trim()) title.value = on ? "" : cfg.titleRead;
      title.classList.toggle("ro", !on);
    }
    // Чтение и правка держат разные рамку и паддинги, и высота заголовка
    // считается заново: прежний inline-размер вчитывал в поле лишние строки
    // или резал его на телефоне (замер QA 2026-11-05).
    fitTitle();
    if (file && file.setEdit) file.setEdit(on);
    if (deps && deps.setEdit) deps.setEdit(on);
    rankMode(on);
    dressPen();
    if (cfg.onEdit) cfg.onEdit(on);
  };
  out.setEdit = setEdit;
  // Вход в разговор стоит в той же строке, что карандаш и режим чтения: это
  // такое же действие над открытой задачей, и отдельной дороги ему не нужно
  // (решение пользователя). Кнопка та же, что в строке доски и в накопителе,
  // чтобы вход в чат везде выглядел одинаково.
  // Строку кнопка получает целиком: адрес идущего хода (run_chat) несёт она, и
  // с одним ID кнопка цели искала разговор среди видимых чатов задачи, где
  // скрытого витка нет, и открывала вчерашний груминг (DK-938).
  if (has.chat && cfg.id) {
    modes.append(rowChatBtn(cfg.project, cfg.chatRow || { id: cfg.id }));
  }
  if (has.pencil) {
    const pen = el("button", "tpen");
    dressPen = () => {
      pen.classList.toggle("on", edit);
      pen.replaceChildren(icon(edit ? "close" : "i-pen"));
      pen.title = edit ? "Закончить правку" : (cfg.penLabel || "Править задачу");
      pen.setAttribute("aria-label", pen.title);
    };
    pen.addEventListener("click", () => { setEdit(!edit); });
    modes.append(pen);
  } else if (cfg.penOff) {
    // Правка заперта не поломкой, и экран обязан это сказать: карандаш стоит
    // на своём месте погашенным, а причина замка приходит подсказкой. Признак
    // disabled тут не ставится, браузер не показывает подсказку на выключенной
    // кнопке, а нажимать нечего и так, обработчика у неё нет.
    const pen = withTip(el("button", "tpen off"), cfg.penOff);
    pen.append(icon("i-pen"));
    pen.setAttribute("aria-disabled", "true");
    pen.setAttribute("aria-label", cfg.penOff);
    modes.append(pen);
  }
  // Режим чтения: описание занимает всю колонку, остальное уходит с глаз. Пара
  // к этой кнопке стоит в углу самого описания, иначе развёрнутый текст накрыл
  // бы строку статуса вместе с переключателем.
  let setRead = () => {};
  if (has.read) {
    const read = el("button", "tpen");
    read.append(icon("i-read"));
    setRead = (on) => {
      read.classList.toggle("on", on);
      read.title = on ? "Выйти из режима чтения" : "Режим чтения";
      read.setAttribute("aria-label", read.title);
      // Страница помечается целиком, а не по одному узлу: описание в режиме
      // чтения лежит поверх колонки, и всё, что стоит под ним, обязано уйти с
      // глаз. Прежде уходило не всё: командная панель строки статуса выписана
      // из потока своим слоем и рисовалась поверх текста, отчего кнопка
      // «Выполнить» стояла на первых строках постановки (замечание
      // пользователя, узкий экран). Мера общая по построению: что бы ни
      // появилось на странице завтра, в режиме чтения его не видно.
      page.classList.toggle("reading", on);
      if (file && file.setWide) file.setWide(on);
    };
    setRead(false);
    read.addEventListener("click", () => { setRead(!read.classList.contains("on")); });
    modes.append(read);
  }

  // Сохранение и действия одной полосой над содержимым (макет «02 Задача»):
  // отдельной карточки действий нет, а надписи про пустую правку нет вовсе. У
  // нетронутой формы нет и самих кнопок правки, они приходят с первым
  // изменением поля вместе с разделителем; на форме заведения сохранять есть
  // что с первого касания, и кнопка там стоит всегда.
  const bar = el("div", cfg.flatBar ? "abar bare" : "card abar");
  const save = barBtn("btn btn-acc", cfg.saveLabel || "Сохранить", "i-done");
  // Вторая кнопка сохранения: тот же рубеж и та же ручка, но своя дорога после
  // записи. Форма записи черновика стоит на паре «Сохранить» и «Сохранить и
  // грумить» либо «Сохранить и выполнить», и обе кнопки живут и гаснут
  // вместе. Вторая собрана составной кнопкой runControl (DK-1043): меню несёт
  // исход записи, а при выборе подписки и яруса и их, той же формой, что у
  // экрана записи. Клик по широкой половине и выбор строки меню зовут
  // cfg.saveMore.onSave сами, второго обработчика тут больше нет.
  const more = cfg.saveMore
    ? runControl("", "", (label) => barBtn("btn btn-acc", label, cfg.saveMore.icon || "i-play"),
      cfg.saveMore.label, false, cfg.saveMore.tip || "", "", "",
      (harness, tier, mode, effort) => (cfg.saveMore.onSave ? cfg.saveMore.onSave(harness, tier, mode, effort) : null),
      cfg.saveMore.tiers, cfg.saveMore.modes)
    : null;
  const drop = barBtn("btn", "Отменить правку", "close");
  const sep = el("span", "div");
  const bad = el("div", "error", "");
  save.hidden = true;
  drop.hidden = true;
  sep.hidden = true;
  bar.append(save);
  if (more) {
    more.hidden = true;
    bar.append(more);
  }
  // Выход с формы стоит рядом с сохранением: решение «записать или уйти»
  // человек принимает в одном месте, и держать выход в другом углу экрана
  // значило бы искать его глазами. У правки задачи выхода нет, там его роль
  // играет «Отменить правку».
  const quit = cfg.onQuit ? barBtn("btn bquit", cfg.quitLabel || "Отмена", "close") : null;
  if (quit) {
    bar.append(quit);
    quit.addEventListener("click", () => { cfg.onQuit(quit); });
  }
  out.quit = quit;
  bar.append(drop, sep);
  // Кнопки уезжают в командную панель, а подписи причин остаются полосой: в
  // углу строки статуса им не поместиться, а без них погашенная кнопка молчит
  // о том, чего ждёт.
  const actions = cfg.actions || [];
  const notes = [];
  for (const node of actions) {
    if (String(node.className || "").split(" ").includes("hint")) notes.push(node);
    else acts.append(node);
  }
  for (const node of notes) bar.append(node);
  bar.append(bad);
  save.addEventListener("click", () => { if (!save.disabled && cfg.onSave) cfg.onSave(); });
  drop.addEventListener("click", () => { if (cfg.onDrop) cfg.onDrop(); });
  out.bar = bar;
  out.title = title;
  out.titleFrame = titleFrame;
  out.titleMsg = titleMsg;
  out.save = save;
  out.saveMore = more;
  out.bad = bad;

  // Полоса в разметку не встаёт, пока показывать в ней нечего: прятать её
  // стилями нельзя, рамка карточки осталась бы на экране. Мера пустоты это
  // действия экрана и тронутая форма, а не наличие кнопки: «Сохранить» с
  // «Отменить» лежат тут всегда, просто скрытыми.
  let placed = false;
  const narrow = window.matchMedia("(max-width:900px)");
  const placeBar = (force) => {
    if (force) {
      bar.remove();
      placed = false;
    }
    // Мера пустоты теперь одна: правка. Действия уехали в командную панель, и
    // полоса живёт ради «Сохранить», «Отменить правку» и отказа.
    if (!notes.length && save.hidden && (!more || more.hidden) && !quit && !bad.textContent) {
      if (placed) {
        bar.remove();
        placed = false;
      }
      return;
    }
    if (placed) return;
    // На телефоне полоса идёт под содержимым, на ноутбуке над ним, теми же
    // местами, что держит раскладка экрана. Строки статуса может не быть вовсе
    // (форма черновика: ни типа, ни цены, ни пометок), и тогда полоса встаёт
    // после шапки: у узла вне дерева after не делает ничего, и кнопка
    // «Записать черновик» пропадала с экрана совсем.
    if (narrow.matches) page.append(bar);
    else if (chips.parentNode) chips.after(bar);
    else head.after(bar);
    placed = true;
  };
  out.placeBar = placeBar;

  // Рубеж формы спрашивается у экрана: он же говорит, тронута ли она. Отказ
  // гасит кнопку и стоит словами рядом, а не после похода на сервер. Порог off
  // гасит кнопку без слов: у формы черновика отказ подсвечивает поле на месте,
  // и полоса под кнопками молчит (макет DK-447).
  function touch() {
    const state = (cfg.check ? cfg.check() : null) || {};
    const dirty = Boolean(state.dirty) || Boolean(cfg.always);
    const refusal = dirty ? state.refusal || "" : "";
    const off = state.off === undefined ? false : Boolean(state.off);
    bad.textContent = refusal;
    save.disabled = !dirty || Boolean(refusal) || off;
    save.hidden = !dirty;
    if (more) {
      more.disabled = save.disabled;
      more.hidden = save.hidden;
    }
    drop.hidden = !dirty || Boolean(cfg.always);
    sep.hidden = drop.hidden;
    placeBar(false);
  }
  out.touch = touch;

  for (const node of cfg.top || []) page.append(node);

  // Ранг стоит над описанием: на телефоне он сворачивается в одну строку с
  // суммой, и переносить его вниз незачем. Свёрнут он с самого начала,
  // разворачивает нажатие на строку; на ноутбуке карточка открыта всегда.
  if (has.rank) {
    const rank = el("div", "card rcard rfolded");
    const rtop = el("div", "rtop");
    // Слева итог крупно, дальше сами поля правки. Надписи «Ранг» и «по
    // RANKING.md» тут больше нет: крупное число в этом месте экрана ничем
    // другим быть не может, а откуда правило, спрашивают в самом RANKING.md.
    // Нет и повтора слагаемых числами справа: те же пять значений стоят в
    // полях правки строкой ниже, и блок занимал вдвое больше места, чем
    // говорил (замечание пользователя).
    const big = el("div", "rbig");
    const sum = el("span", "v", "0");
    const note = el("span", "f", "");
    // В просмотре слагаемые стоят компактной строкой текста при итоге, а
    // жирные поля правки не показываются вовсе: читателю нужны значения, а не
    // пять селектов (замечание пользователя). Поля приходят карандашом, вместе
    // с остальной правкой формы.
    const view = el("span", "rview");
    // Хвост разбора: своя сумма пяти ручек и поправки к ней. Узел свой, а не
    // кусок строки слагаемых, потому что ID источника подтяжки тут
    // кликабельный, и текстом его не сделать.
    const tail = el("span", "radj");
    big.append(sum, note, view, tail);
    // Разворот это настоящая кнопка, и клавиатура достаётся ей даром: Enter и
    // пробел жмут её сами. Ширину при этом никто не спрашивает, кнопку прячут
    // стили, а спрятанная кнопка ни в обход табом, ни под палец не попадает.
    const fold = el("button", "rfold", "развернуть");
    fold.setAttribute("aria-expanded", "false");
    rtop.append(big, fold);
    const foldRank = () => {
      // На ноутбуке блок стоит одной строкой в 32 точки, и разворачивать в нём
      // нечего: полей правки в просмотре нет вовсе. «Развернуть» там открывает
      // тот же редактор ранга, что и карандаш формы (замечание 6 приёмки). На
      // телефоне кнопка по-прежнему разворачивает сам блок.
      if (!narrowScreen() && !rank.classList.contains("redit")) {
        setEdit(true);
        return;
      }
      const shut = rank.classList.toggle("rfolded");
      fold.textContent = shut ? "развернуть" : "свернуть";
      fold.setAttribute("aria-expanded", shut ? "false" : "true");
    };
    // Нажатие на всю строку остаётся: пальцем целятся в неё, а не в слово. С
    // кнопки нажатие дальше не идёт, иначе ранг свернулся бы дважды.
    rtop.addEventListener("click", foldRank);
    fold.addEventListener("click", (ev) => {
      ev.stopPropagation();
      foldRank();
    });
    rank.append(rtop);
    const rbody = el("div", "rbody");
    rank.append(rbody);
    // Крупным числом идёт итог строки, тот же, что в списке доски. Поправки к
    // рангу (бонус за дешевизну, подтяжка итога от задачи, которую эта держит)
    // считает taskctl, и сумма пяти ручек это только своя часть ранга: пока
    // форма складывала её сама, одна и та же задача показывала 64 в списке и
    // 38 в форме (DK-650). Своя сумма осталась рядом мельче и пересчитывается
    // на месте, поэтому правка ручкой по-прежнему видна до сохранения; итог
    // пересчитает утилита, когда правка до неё доедет.
    const rankRow = cfg.rankRow || {};
    const adjs = rankRow.adjustments || [];
    const drawRank = () => {
      const own = form.parts.reduce((a, b) => a + Number(b), 0);
      const total = typeof rankRow.r === "number" ? rankRow.r : own;
      sum.textContent = String(total);
      view.textContent = RANK_PARTS
        .map((part, i) => part.name.toLowerCase() + " " + Number(form.parts[i]))
        .join(", ");
      tail.replaceChildren();
      if (own === total && !adjs.length) return;
      tail.append(el("span", "radj1", "своя сумма " + own));
      for (const adj of adjs) {
        const one = el("span", "radj1");
        if (adj.from) {
          one.append(el("span", "", "подтянут от "));
          // Источник подтяжки открывается отсюда: сегодня его ищут грепом по
          // доске, а из формы не видно даже, что итог чужой.
          const go = el("button", "rfrom", adj.from);
          go.type = "button";
          go.addEventListener("click", (ev) => {
            ev.stopPropagation();
            goKeepingChat(cfg.project + "/" + adj.from);
          });
          one.append(go);
        } else {
          const delta = Number(adj.delta || 0);
          one.textContent = "цена " + (adj.name || "") + " " +
            (delta > 0 ? "+" : "") + delta;
        }
        tail.append(one);
      }
    };
    rankMode = (on) => { rank.classList.toggle("redit", on); };
    RANK_PARTS.forEach((part, i) => {
      const line = el("div", "rrow");
      line.append(el("span", "nm", part.name));
      line.append(el("span", "why", part.why));
      line.append(pickField("", part.values, form.parts[i], (v) => {
        // Правится одно слагаемое, остальные остаются прежними: пропущенное
        // сервер берёт из строки, а не считает нулём.
        form.parts[i] = Number(v);
        drawRank();
        touch();
      }));
      rbody.append(line);
    });
    drawRank();
    page.append(rank);
    out.rank = rank;
    out.rankSum = sum;
    out.rankNote = note;
  }

  // Описание и зависимости идут одной строкой под рангом. Колонок на экране
  // нет ни на какой ширине: ранг ушёл из правой колонки строкой во всю ширину,
  // и держать колонку ради одних зависимостей стало не за чем.
  const grid = el("div", "tgrid");
  if (has.file || has.deps) page.append(grid);
  if (has.file) {
    file = filePanel(cfg.project, cfg.id, cfg.detail || {}, form, touch, edit, has.make, cfg.fileCaption);
    // Кнопка в углу развёрнутого описания и кнопка в строке статуса это один
    // переключатель: нажатая любая из них возвращает страницу в обычный вид.
    file.onWideOff = () => { setRead(false); };
    grid.append(keyed(file, cfg.key + "-text"));
    out.file = file;
  }
  if (has.deps) {
    deps = depsCard(cfg.project, cfg.id, cfg.after || [], cfg.blocks || [],
      { ro: Boolean(cfg.depsRO), local: cfg.localDeps || null, afterNote: cfg.afterNote || "",
        armed: Boolean(cfg.armed), arm: cfg.arm || null, sect: cfg.sect || "" });
    grid.append(deps);
  }
  if (cfg.links && ((cfg.links.lld || []).length || (cfg.links.tasks || []).length)) {
    grid.append(linksCard(cfg.project, cfg.links));
  }
  for (const node of cfg.extra || []) page.append(node);

  setEdit(edit);
  watchTaskLayout(placeBar);
  touch();
  return out;
}

// Место полосы действий зависит от ширины окна, и держит его подписка, а не
// снимок в момент отрисовки: окно растягивают, планшет поворачивают, и экран
// при этом не перерисовывается. Подписка одна на весь дашборд: следующая
// отрисовка формы снимает прежнюю, иначе слушатели копились бы с каждым
// переходом и двигали полосу в выброшенной разметке.
let taskLayoutWatch = null;
function watchTaskLayout(placeBar) {
  if (taskLayoutWatch) {
    taskLayoutWatch.mq.removeEventListener("change", taskLayoutWatch.place);
    taskLayoutWatch = null;
  }
  const mq = window.matchMedia("(max-width:900px)");
  const place = () => { placeBar(true); };
  place();
  mq.addEventListener("change", place);
  taskLayoutWatch = { mq, place };
}

// Экран записи вместо формы задачи: адрес заменяется, а не толкается в
// историю, иначе «назад» возвращало бы на тот же ID, а он ведёт сюда же, и
// выхода из пары экранов не было бы вовсе. Хвост разговора едет с ним: панель
// это хвост адреса, и подмена экрана под ней разговор не рвёт.
function goDraftInstead(project, id) {
  const chat = route().chat;
  const to = "#" + project + "/draft/" + id + (chat ? "/chat/" + chat : "");
  if (location.hash !== to) history.replaceState(history.state || {}, "", to);
  return refresh();
}

// Форма задачи вместо экрана записи: та же подмена, что и в обратную сторону, и
// по тем же причинам. Дорога сюда одна: груминг увёл запись из накопителя
// заведённой задачей, пока форма была открыта (DK-719).
function goTaskInstead(project, id) {
  const chat = route().chat;
  const to = "#" + project + "/" + id + (chat ? "/chat/" + chat : "");
  if (location.hash !== to) history.replaceState(history.state || {}, "", to);
  return refresh();
}

// Оболочка экрана задачи: хлебная крошка с номером и слова о том, что строка
// читается. Рисуется она в тот же ход, что и нажатие, чтобы человек видел
// ответ на своё нажатие сразу, а не через круг по сети (тот же приём, что у
// переключения разговоров). Настоящий экран встаёт поверх неё, когда приедет
// строка.
function taskShell(project, id) {
  const groups = document.getElementById("groups");
  const page = el("div", "tpage");
  // Крошек у экрана задачи нет, и оболочка их не рисует: иначе первый же ход
  // показывал бы строку, которая тут же пропадёт под настоящим экраном.
  const card = el("div", "card");
  card.append(el("div", "hint", "Читаем " + id + "..."));
  page.append(card);
  // Оболочка встаёт тем же ключом, что и настоящий экран, и с отпечатком,
  // какого у данных не бывает: приехавшая строка сменит её одной подменой
  // узла, а не пересборкой коробки.
  groups.replaceChildren(keyed(page, TASK_PKEY, "shell"));
}

// Отпечаток нарисованного экрана задачи: весь ответ ручки, из которого он и
// собран. Ручка отдаёт строку, текст постановки, связи и зависимости, и всё
// это читается с диска, поэтому от времени отпечаток не зависит: возврат в
// окно при нетронутой задаче даёт ту же строку, а значит и рисовать нечего.
// Живая работа приезжает списком проектов, и её признаки берутся полями, а не
// целым объектом: время последнего хода меняется каждые несколько секунд, а
// экран от него не зависит (тот же выбор, что у доски).
function taskPaintSign(project, id, r, works) {
  const work = (works || []).find((w) => w.id === id);
  return [project, id, r.ok ? "ok" : "no" + r.status,
    JSON.stringify(r.body || null),
    work ? [work.live || "", work.via || "", work.model || "", work.harness || ""].join(",") : "",
    harnessSign()].join("|");
}

// Узел экрана среди детей коробки: экран лежит прямым ребёнком, и искать его
// обходом поддерева незачем.
function paintedNode(box, key) {
  for (const kid of (box && box.children) || []) {
    if (kid.dataset && kid.dataset.pkey === key) return kid;
  }
  return null;
}

function taskForm(cfg) {
  const { project, id, detail, row } = cfg;
  const capabilities = cfg.capabilities || {};
  // Черновик формы: поля правятся у себя, а на сервер уезжают вместе.
  const base = (row.r_parts || []).map(Number);
  const form = {
    title: row.title || "",
    type: row.type || "task",
    cost: row.cost || "-",
    parts: base.slice(),
    due: row.due || "",
    control: row.control == null ? "" : String(row.control),
    text: detail.text || "",
  };
  const patchBody = () => {
    const out = {};
    if (form.title.trim() && form.title.trim() !== (row.title || "")) out.title = form.title.trim();
    if (form.type !== (row.type || "task")) out.type = form.type;
    if (form.cost !== (row.cost || "-")) out.cost = form.cost;
    const parts = RANK_PARTS.map((_, i) => (form.parts[i] === base[i] ? null : form.parts[i]));
    if (parts.some((v) => v !== null)) out.r_parts = parts;
    // Срок едет прочерком снятия, а не пустой строкой: пустое поле значит
    // «не трогать», и иначе снятый срок не отличался бы от нетронутого.
    if (form.due !== (row.due || "")) out.due = form.due || "-";
    // Контроль едет тем же правилом: прочерк снимает, пустое поле не трогает.
    // Значение проверяет taskctl, клиент гонять его не обязан.
    const hadControl = row.control == null ? "" : String(row.control);
    if (form.control !== hadControl) out.control = form.control === "" ? "-" : form.control;
    return out;
  };
  // Текст файла едет, только когда он вправду изменён: PUT переписывает
  // постановку целиком, и лишний заход коммитил бы её впустую.
  const textBody = () => (detail.file && form.text !== (detail.text || "") ? form.text : null);

  form.after = (detail.after || []).map((dep) => dep.id);
  const cleanAfter = JSON.stringify(form.after);
  // Срок и контроль стоят одним блоком над описанием и открыты сразу, без
  // карандаша (находки 4 и 6 DK-1503): срок это часть строки, которую читают
  // на каждом заходе, и прятать его за режимом правки значило прятать половину
  // смысла строки. Дата выбирается пикером поля, а контроль считается от срока
  // и потому живёт рядом, а не отдельной карточкой: без срока его не ставит
  // taskctl, снятие контроля срок не трогает, а снятие срока при живом
  // контроле taskctl отбивает сам, словами в ответе правки.
  const dueBox = el("fieldset", "dfield duebox");
  dueBox.append(el("legend", "", "срок и контроль"));
  const dueInput = el("input", "duein");
  dueInput.type = "date";
  dueInput.value = form.due;
  dueInput.setAttribute("aria-label", "срок задачи " + id + ", дата");
  const dueClear = el("button", "btn duereset", "Снять срок");
  dueClear.type = "button";
  dueClear.title = "Убрать срок со строки";
  const dueNow = () => {
    form.due = dueInput.value || "";
    dueClear.hidden = !form.due;
    view.touch();
  };
  dueInput.addEventListener("change", dueNow);
  dueInput.addEventListener("input", dueNow);
  dueClear.addEventListener("click", () => {
    dueInput.value = "";
    dueNow();
  });
  dueClear.hidden = !form.due;
  const controlInput = el("input", "duein ctrl");
  controlInput.type = "number";
  controlInput.min = "0";
  controlInput.max = "365";
  controlInput.placeholder = "дней до срока";
  controlInput.value = form.control;
  controlInput.setAttribute("aria-label", "контроль задачи " + id + ", за сколько дней до срока проверка работ");
  const controlClear = el("button", "btn duereset", "Снять контроль");
  controlClear.type = "button";
  controlClear.title = "Убрать контроль со строки";
  const controlNow = () => {
    form.control = controlInput.value;
    controlClear.hidden = form.control === "";
    view.touch();
  };
  controlInput.addEventListener("change", controlNow);
  controlInput.addEventListener("input", controlNow);
  controlClear.addEventListener("click", () => {
    controlInput.value = "";
    controlNow();
  });
  controlClear.hidden = form.control === "";
  dueBox.append(dueInput, dueClear, el("span", "ctrlword", "контроль"), controlInput, controlClear);

  const view = formPage({
    key: "task", project, id, detail, chatRow: row, rankRow: row,
    num: row.id, titleLabel: "заголовок задачи " + id,
    titleRead: cfg.titleRead || "", titleHint: cfg.titleHint || "",
    form, chips: cfg.chips || [], tailChips: cfg.tailChips || [], top: cfg.top || [],
    afterChips: (cfg.afterChips || []).concat(dueBox),
    crumb: cfg.crumb || [], links: detail.links || null,
    has: { title: true, type: true, cost: true, rank: true, deps: true,
      chat: Boolean(capabilities.ownChat), file: true, make: Boolean(capabilities.work),
      pencil: !cfg.decided && !cfg.isNew, read: true },
    after: detail.after || [], blocks: detail.blocks || [],
    localDeps: cfg.localDeps ? {
      ids: form.after, extra: cfg.dependencies || [],
      change: () => view.touch(),
    } : null,
    depsRO: Boolean(cfg.decided),
    armed: Boolean(detail.armed), arm: detail.arm || null, sect: row.sect || "",
    actions: cfg.actions || [],
    edit: Boolean(cfg.edit), always: Boolean(cfg.isNew), flatBar: Boolean(cfg.isNew),
    saveLabel: cfg.isNew ? "Сохранить задачу" : "Сохранить",
    penOff: cfg.decided ? "Решённую задачу править нельзя: исход уже применён к записи" : "",
    ...(cfg.onQuit ? { quitLabel: "Не заводить", onQuit: cfg.onQuit } : {}),
    onEdit: cfg.onEdit,
    check: () => {
      const patch = patchBody();
      const text = textBody();
      const dirty = Object.keys(patch).length > 0 || text !== null || JSON.stringify(form.after) !== cleanAfter;
      if (cfg.onDirty) cfg.onDirty(dirty);
      return { dirty, refusal: draftRefusal(form, text), off: Boolean(cfg.decided) };
    },
    onSave: () => {
      const patch = patchBody();
      const text = textBody();
      if (draftRefusal(form, text)) return;
      Promise.resolve(cfg.onSave({ form, patch, text })).catch(console.error);
    },
    onDrop: cfg.onDrop,
  });
  if (cfg.decided) {
    for (const node of view.page.querySelectorAll("input, select, textarea, .duereset")) node.disabled = true;
  }
  view.form = form;
  return view;
}

// pre это заказ строки, отправленный до сборки экрана: переход по ссылке шлёт
// его в тот же ход, что и запрос списка проектов, и ждёт их вместе, а не по
// очереди. Пусто у обычной перерисовки, и тогда строка заказывается тут.
async function renderTask(project, works, id, pre) {
  const groups = document.getElementById("groups");
  const r = await (pre || api(taskPath(project, id)));
  // За ID стоит запись накопителя, а не строка доски: так приходит упоминание
  // черновика в разговоре, у которого своей строки ещё нет. Формы задачи для
  // него не существует, и экран уходит на запись, а не показывает отказ.
  if (!r.ok && r.body && r.body.draft) {
    return goDraftInstead(project, r.body.draft);
  }
  if (taskDraft.id === id && taskDraft.dirty) {
    // В форме лежит правка: перерисовка стёрла бы её вместе с введённым
    // текстом, поэтому экран остаётся как есть, а уехавшая строка отмечается
    // пометкой.
    if (r.ok && taskSeen(r.body) !== taskDraft.seen) taskStale(project, works, id);
    return;
  }
  // Экран уже нарисован из этих же данных: обновление по фокусу окна не
  // трогает тогда ничего вовсе. Пересборка уводила из-под руки всё сразу,
  // место чтения длинного файла цели, раскрытый аккордеон и каретку в поле
  // правки (DK-411).
  const sign = taskPaintSign(project, id, r, works);
  const shown = paintedNode(groups, TASK_PKEY);
  if (shown && (shown.dataset.psign || "") === sign) return;
  // Экран собирается заново, значит и живые потоки его уходят вместе с ним:
  // журнал витка и план агента поднимутся заново на новом узле.
  closeAgentLive();
  // Готовый узел встаёт на место прежнего одной подменой, а не на опустевшей
  // коробке: список тогда не теряет прокрутку.
  const place = (page) => { sync(groups, [{ key: TASK_PKEY, sign, make: () => page }]); };

  if (!r.ok) {
    const page = el("div", "tpage");
    const card = el("div", "card");
    card.append(el("div", "error", r.body.error || "задача не прочиталась"));
    page.append(card);
    place(page);
    return;
  }
  const detail = r.body;
  const row = detail.row || {};
  // Крошек у экрана задачи нет вовсе. Ссылка на доску переехала в название
  // проекта наверху страницы, а номер стоит крупно над заголовком: строка с
  // тем же номером и той же ссылкой была третьим показом одного и того же
  // (разбор пользователя). Состояние строки и дата правки уехали в полосу
  // чипов, к типу с ценой.
  const stateChips = [];
  if (row.moved) {
    stateChips.push(withTip(el("span", "stale dashed", whenShort(row.moved)), whenTip(row.moved)));
  }

  // Закрытая задача открывается чтением тем же составом, что живая (DK-850):
  // тип, приоритет и дата закрытия чипами, зависимости в обе стороны без
  // кнопок правки, связи, файл постановки, план агента и журнал у цели. Строки
  // на доске у неё нет, править нечего, и на месте карандаша стоит погашенная
  // кнопка со словами об архиве. Цены и ранга в архиве нет, и чипов под них
  // нет тоже. Прежде экран обрывался на файле, и какие задачи закрытая
  // держала, с него было не узнать.
  if (row.closed) {
    const closedGoal = /^Цель:/.test(row.title || "");
    const chips = [el("span", "chip c-check", "закрыта " + row.closed)];
    if (row.type && row.type !== "task") chips.push(el("span", "chip", row.type));
    // Закрытая цель помечена целью тем же чипом, что живая: состав экрана у
    // них один, а журнал витка ниже без этого чипа стоял бы без объяснения.
    if (closedGoal) chips.push(el("span", "chip c-goal", "цель"));
    const tail = [];
    if (row.p) tail.push(el("span", "chip dashed" + (row.p === "P0" || row.p === "P1" ? " c-p1" : ""), row.p));
    for (const chip of stateChips) tail.push(chip);
    const view = formPage({
      key: "task", project, id, detail, chatRow: row,
      chips, tailChips: tail,
      num: row.id, titleText: row.title || id,
      form: { text: detail.text || "" },
      links: detail.links || null,
      has: { file: true, read: true, chat: true, deps: true },
      after: detail.after || [], blocks: detail.blocks || [],
      depsRO: true,
      afterNote: detail.after_note || "",
      penOff: "Задача в архиве, правки нет: строка закрыта и с доски ушла.",
    });
    place(view.page);
    wireTaskPlan(project, id, view.page);
    if (closedGoal) {
      const jp = pane("Журнал витка", "источник назовёт сервер");
      jp.card.classList.add("jbottom");
      view.page.append(jp.card);
      wireJournal(project, id, jp.body, jp.sub);
    }
    return;
  }

  const isGoal = /^Цель:/.test(row.title || "");
  const work = (works || []).find((w) => w.id === id);

  // Тот же признак работы, что и в строке списка, и теми же словами: решение
  // «продолжить или не трогать» принимают чаще всего на этом экране. Признаки
  // живости переехали сюда с экрана агента (DK-435): разговор ушёл в панель, а
  // чем занята задача это предмет самой задачи. Этап работы отсюда съехал
  // шапкой и степпером под чипы (DK-1119, макет 2b): чип-строка журнала не
  // читалась индикатором и дублировала точку у номера. Состояние строки идёт
  // первым чипом полосы: раньше оно стояло отдельной строкой над заголовком,
  // рядом со ссылкой на доску, и полоса с типом, ценой и бакетом начиналась
  // мимо него (решение пользователя).
  const chips = [row.section ? el("span", "chip", row.section) : null,
    liveChip(work), waitChip(row), talkChip(row), forkChip(row)].filter(Boolean);
  // Чипа «цель» нет и тут: слово «Цель:» стоит первым в заголовке над полосой
  // (замечание 9 приёмки).
  const tail = [withTip(el("span", "chip dashed" +
    (row.p === "P0" || row.p === "P1" ? " c-p1" : ""), row.p), P_HINT)];
  // Глубина размышления стоит вторым чипом, сразу за приоритетом (DK-1570,
  // макет показа уровня): рядом с ним человек ищет, чем сейчас живёт строка.
  const lvl = effortChip(row);
  if (lvl) tail.push(lvl);
  if (row.fail) tail.push(withFull(el("span", "chip c-block cwhy", "провал: " + row.fail), row.fail));
  if (row.block) tail.push(withFull(el("span", "chip c-block cwhy", "блок: " + row.block), row.block));
  const accept = acceptChip(row);
  if (accept) tail.push(accept);
  const due = dueChip(row);
  if (due) tail.push(due);
  const ctl = controlChip(row);
  if (ctl) tail.push(ctl);
  for (const chip of stateChips) tail.push(chip);

  // Состав цели стоит над содержимым: с экрана цели смотрят прежде всего на
  // него. Ждать его отрисовка задачи не обязана, состав приезжает отдельным
  // запросом и встаёт на своё место сам.
  const top = [];
  if (isGoal) {
    const comp = el("div", "");
    top.push(comp);
    goalComposition(project, id, comp).catch(console.error);
  }

  const view = taskForm({
    project, id, detail, row, chips, tailChips: tail, top,
    afterChips: [taskStatusFormBlocks(row)],
    capabilities: { work: true, ownChat: true },
    actions: taskActions(project, id, row),
    edit: taskDraft.id === id && taskDraft.edit,
    onEdit: (on) => { taskDraft.id = id; taskDraft.edit = on; },
    onDirty: (dirty) => { taskDraft.id = id; taskDraft.dirty = dirty; },
    onSave: ({ patch, text }) => saveTaskDraft(project, id, Object.keys(patch).length ? patch : null, text),
    onDrop: () => {
      taskDraft.dirty = false;
      taskDraft.edit = false;
      const shown = paintedNode(groups, TASK_PKEY);
      if (shown) shown.dataset.psign = "";
      renderTask(project, works, id).catch(console.error);
    },
  });
  place(view.page);

  // План агента блоком под постановкой: те же пункты, что делениями на кольце
  // в шапке разговора. Плана нет, значит блока нет вовсе: заглушка «плана нет»
  // говорила бы о нашей бедности, а не о задаче.
  wireTaskPlan(project, id, view.page);

  // Журнал витка стоит последним блоком экрана, под целью и постановкой
  // (замечание 13): туда за ним и идут, а сверху он отжимал вниз то, ради чего
  // экран открывают. Панель стоит только у цели и у задачи с живой работой: у
  // остальных источника у журнала нет вовсе.
  if (isGoal || work) {
    const jp = pane("Журнал витка", "источник назовёт сервер");
    // Зелёная точка вместо слов «хвост дописывается»: живость журнала это
    // состояние, а не сообщение, и строкой текста она занимала место шапки.
    jp.head.append(el("span", "dot pulse"));
    // Отступ сверху: журнал стоит последним блоком, и без него он слипался с
    // зависимостями над собой в одну простыню.
    jp.card.classList.add("jbottom");
    view.page.append(jp.card);
    wireJournal(project, id, jp.body, jp.sub);
  }

  taskDraft.id = id;
  taskDraft.dirty = false;
  taskDraft.seen = taskSeen(detail);
  view.touch();
}

// Живые потоки экрана: EventSource журнала витка, таймер снимка груминга.
// Закрываются при любом уходе с экрана, иначе соединения копились бы с каждым
// переходом.
let agentLive = [];

// Поколение живых потоков экрана: уход с него его меняет. Журнал сначала ходит
// за ответом сервера и только потом поднимает EventSource, и запоздавший ответ
// прежнего экрана открывал поток уже после того, как остальные закрыли: он
// дописывал строки в снятую с экрана коробку (DK-290). Ответ чужого поколения
// дальше не идёт.
let liveGen = 0;
function closeAgentLive() {
  liveGen += 1;
  for (const stop of agentLive) stop();
  agentLive = [];
}

// Живые потоки панели разговора живут своим списком и своим поколением: панель
// стоит над любым экраном и переход между экранами переживает открытой, а уход
// экрана снимает только его потоки. Общий счётчик означал бы, что доска,
// перечитанная по фокусу окна, гасит ленту открытого рядом разговора.
let chatLive = [];
let chatGen = 0;
function closeChatLive() {
  chatGen += 1;
  for (const stop of chatLive) stop();
  chatLive = [];
}

function pane(title, sub) {
  const card = el("div", "card pane");
  const head = el("div", "phd");
  head.append(el("b", "", title));
  const subEl = el("span", "", sub);
  head.append(subEl);
  const body = el("div", "pbd");
  card.append(head, body);
  return { card, head, sub: subEl, body };
}

function say(box, cls, text, keep) {
  // keep это узлы, которые стоят в коробке постоянно (местные пузыри в скролле
  // ленты) и переживают слова пустоты и ошибки: у пустого чата свои реплики
  // тоже показываются, а не стираются заглушкой (DK-1379).
  box.replaceChildren(el("div", cls, text), ...(keep || []));
}

// Строка журнала: время отдельным тоном, как в макете «03 Агент».
function logLine(line) {
  const div = el("div");
  const m = line.match(/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}) ([\s\S]*)$/);
  if (m) {
    div.append(el("span", "t", m[1]), document.createTextNode(" " + m[2]));
  } else {
    div.textContent = line;
  }
  return div;
}

// Журнал цикла: SSE-хвост .devkit/goal-<ID>.log. Отсутствие журнала сервер
// называет событием note, слова видны вместо пустого экрана.
function wireJournal(project, id, body, sub) {
  body.classList.add("log");
  const es = new EventSource("/api/projects/" + encodeURIComponent(project) +
    "/goals/" + encodeURIComponent(id) + "/log?stream=1");
  agentLive.push(() => es.close());
  // Источник журнала говорит сервер: у цели под оболочкой это goal-<ID>.log, у
  // цели, которую ведёт живой чат, раздел «Журнал» файла цели (DK-255).
  es.addEventListener("source", (ev) => { sub.textContent = ev.data; });
  es.addEventListener("note", (ev) => { say(body, "empty", ev.data); });
  es.onmessage = (ev) => {
    if (body.firstChild && body.firstChild.className === "empty") body.replaceChildren();
    body.append(logLine(ev.data));
    body.scrollTop = body.scrollHeight;
  };
}

// Время реплики в поясе того, кто смотрит: в транскрипте оно записано с
// зоной, и вырезка символов из строки показывала бы UTC. Нераспознанная метка
// не выдумывается, от неё остаются те же символы, что и раньше.
function localTime(stamp) {
  const d = new Date(stamp);
  if (!stamp || isNaN(d.getTime())) return String(stamp || "").slice(11, 16);
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

// Разделитель дня и ключ, по которому реплики в него собираются: день тоже
// местный, иначе полуночная реплика уезжает в соседнюю дату.
function localDay(stamp) {
  const d = new Date(stamp);
  if (!stamp || isNaN(d.getTime())) return String(stamp || "").slice(0, 10);
  return d.toLocaleDateString([], { day: "numeric", month: "long" });
}

function localDayKey(stamp) {
  const d = new Date(stamp);
  if (!stamp || isNaN(d.getTime())) return String(stamp || "").slice(0, 10);
  return d.toDateString();
}

// Метка времени из того, что приехало с сервера: сессии и накопитель шлют
// unix-секунды, доска шлёт голый день («2026-08-20»), потому что дату строки
// считает taskctl по git blame и времени в ней нет. Точность едет вместе с
// меткой: чего сервер не сказал, того подсказка не выдумывает.
function whenStamp(mark) {
  if (typeof mark === "number" || /^\d+$/.test(String(mark || ""))) {
    const secs = Number(mark);
    if (!secs) return null;
    const at = new Date(secs * 1000);
    return isNaN(at.getTime()) ? null : { at, exact: true };
  }
  const said = String(mark || "");
  const day = /^(\d{4})-(\d{2})-(\d{2})/.exec(said);
  if (!day) return null;
  const at = new Date(Number(day[1]), Number(day[2]) - 1, Number(day[3]));
  return isNaN(at.getTime()) ? null : { at, exact: said.length > 10 };
}

// Давность словами: чем ближе метка, тем она полезнее, и дальше месяца
// подсказка про неё молчит, там читается сама дата.
function whenAgo(stamp, now) {
  const from = Number(now) || Date.now();
  const mins = Math.floor((from - stamp.at.getTime()) / 60000);
  if (mins < 0) return "";
  const days = Math.floor(mins / 60 / 24);
  if (!stamp.exact) {
    if (days <= 0) return "сегодня";
    if (days === 1) return "вчера";
    return days <= 30 ? days + " " + plural(days, "день", "дня", "дней") + " назад" : "";
  }
  if (mins < 1) return "только что";
  if (mins < 60) return mins + " " + plural(mins, "минуту", "минуты", "минут") + " назад";
  const hours = Math.floor(mins / 60);
  if (hours < 24) return hours + " " + plural(hours, "час", "часа", "часов") + " назад";
  return days <= 30 ? days + " " + plural(days, "день", "дня", "дней") + " назад" : "";
}

// Подсказка даты одна на все списки: точная дата со временем и давность
// словами. Прежде подсказка объясняла, что это за дата («перевод в статус
// двигает её же»), а к дате человек наводится за точностью: в ячейке стоит
// день, времени не видно нигде, а что это за дата, сказано в заголовке колонки
// (замечание пользователя).
// Месяц берётся словом из общего списка MONTHS (он же у заголовков дней ленты):
// подсказка говорит по-русски при любой раскладке браузера, а
// toLocaleDateString на английской машине отдавал бы «August 20, 2026» рядом с
// русским «8 дней назад».
// Дата в ячейке списка без века: «26-09-26» вместо «2026-09-26». Первые две
// цифры года одинаковы у всех строк доски и ничего не различают, а колонке они
// стоили восемнадцати точек ширины, которых не хватало заголовку (замечание 5
// приёмки). Полная дата со временем и давностью остаётся в подсказке whenTip.
function whenShort(mark) {
  const said = String(mark || "");
  return /^\d{4}-\d{2}-\d{2}/.test(said) ? said.slice(2, 10) : said;
}

function whenTip(mark, now) {
  const stamp = whenStamp(mark);
  if (!stamp) return "";
  const at = stamp.at;
  const two = (n) => String(n).padStart(2, "0");
  const day = at.getDate() + " " + MONTHS[at.getMonth()] + " " + at.getFullYear();
  const said = stamp.exact
    ? day + " в " + two(at.getHours()) + ":" + two(at.getMinutes())
    : day;
  const ago = whenAgo(stamp, now);
  return ago ? said + ", " + ago : said;
}

// Ссылки http, https и путь материала текущего проекта открываются в новой
// вкладке без доступа к нашей (noopener). javascript: и data: остаются текстом.
// Ссылка на файл репозитория («[tasks/DK-397.md](../tasks/DK-397.md)») в чужую
// вкладку не ведёт вовсе: такой путь открывается экраном дашборда, и разбирает
// его тот же mentionAddr, что и голое упоминание в тексте.
// Для пути материала mdLink создаёт элемент a, задаёт ему href, target и rel и возвращает его в mdInline.
function mdLink(text, href, where) {
  const materialPrefix = "/api/projects/" + encodeURIComponent(where) + "/sessions/";
  const material = where && href.startsWith(materialPrefix) &&
    /^[A-Za-z0-9-]{1,80}\/material\/\d+\/\d+$/.test(href.slice(materialPrefix.length));
  if (/^https?:\/\//i.test(href) || material) {
    const a = el("a", "", text);
    a.href = href;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    return a;
  }
  const addr = where
    ? mentionAddr(where, String(href).replace(/^(?:\.{1,2}\/)+/, "")) || mentionAddr(where, text)
    : "";
  if (addr) return mdGo(text, addr);
  return document.createTextNode(text);
}

// Префиксы досок по проекту (DK, XR): по ним автоссылка узнаёт в реплике ID
// задачи, а обратной дорогой выбирает проект, куда вести. Список приезжает тем
// же ответом, что и колонка проектов, своего запроса тут нет.
const boardPrefixes = new Map();

function rememberPrefixes(projects) {
  for (const p of projects || []) {
    if (p && p.name && p.prefix) boardPrefixes.set(p.name, String(p.prefix).toUpperCase());
  }
}

function projectOfPrefix(pfx) {
  for (const [name, own] of boardPrefixes) {
    if (own === pfx) return name;
  }
  return "";
}

// Проект открытой ленты: автоссылки в репликах ведут в него, а не в проект,
// открытый на доске, потому что разговор бывает чужой. Ставится он там же, где
// адрес картинки (chatShotProject): пузырь рисуется без контекста, и назвать
// проект больше нечем.
let chatFeedProject = "";

// Проект ленты ставится одной дверью, а не присваиванием по месту: зовут её и
// лента разговора, и очередь своих реплик, и обе рисуют одни и те же пузыри.
function chatFeedIn(project) {
  chatFeedProject = project || "";
}

// Проект открытой ленты словом: разметка пузыря спрашивает его тут.
function chatFeedAt() {
  return chatFeedProject;
}

// Куда ведёт упоминание из реплики. ID задачи ведёт на её экран, и строка на
// доске тут по-прежнему не спрашивается: закрытую задачу экран открывает
// архивом, а за ID без строки и без архива стоит запись накопителя, и на неё
// экран задачи уходит сам, по слову сервера (goDraftInstead). Прежде разбор
// на этом и останавливался, ID черновика приводил на форму несуществующей
// задачи, и ссылка с виду не открывалась. Судит тут префикс: имя со своим префиксом
// ведёт в свой проект, с чужим в тот, чья это доска, а незнакомое («UTF-8»,
// «COVID-19») остаётся текстом. Путь документа ведёт на его экран, а файл
// задачи на ту же форму, что и ID.
function mentionAddr(where, text) {
  const path = String(text || "").replace(/^\/+/, "").replace(/^(?:\.{1,2}\/)+/, "");
  if (path.startsWith("#")) {
    const inner = path.slice(1);
    return /^[\w.-]+\/draft\/[A-Za-zА-Я][A-Za-zА-Я0-9]*-\d+(?:\/prepared\/[\w-]+)?$/.test(inner) ? inner : "";
  }
  if (/\.md$/i.test(path)) {
    const doc = path.replace(/^docs\//, "");
    const draft = doc.match(/^(?:tasks\/)?drafts\/(.+)\.md$/);
    if (draft) return where + "/draft/" + draft[1];
    const task = doc.match(/^tasks\/([A-Za-z][A-Za-z0-9]*-\d+)\.md$/);
    if (task) return where + "/" + task[1].toUpperCase();
    if (/^(?:tasks|lld)\//.test(doc)) return where + "/doc/" + doc;
    return "";
  }
  const id = path.toUpperCase();
  const cut = id.indexOf("-");
  if (cut <= 0 || !/^[A-Z][A-Z0-9]*-\d+$/.test(id)) return "";
  const pfx = id.slice(0, cut);
  if (boardPrefixes.get(where) === pfx) return where + "/" + id;
  const alien = projectOfPrefix(pfx);
  return alien ? alien + "/" + id : "";
}

// Ссылка внутрь дашборда: адрес стоит в href, чтобы её можно было открыть
// соседней вкладкой и скопировать, а нажатие идёт через goKeepingChat, иначе
// хэш затёр бы хвост открытой панели и разговор закрывался бы сам собой.
function mdGo(what, addr) {
  // Подписью бывает и готовый узел: путь документа в обратных кавычках остаётся
  // моноширинным, а ссылкой становится обёртка вокруг него.
  const a = el("a", "mdgo");
  if (typeof what === "string") a.textContent = what;
  else a.append(what);
  a.href = "#" + addr;
  a.addEventListener("click", (ev) => {
    if (ev.preventDefault) ev.preventDefault();
    if (ev.stopPropagation) ev.stopPropagation();
    goFromChat(addr);
  });
  return a;
}

// Упоминание задачи или документа в обычном тексте реплики. Разбор идёт только
// по тому, что осталось от строчной разметки текстом: ID в обратных кавычках и
// в блоке кода сюда не попадает вовсе, и команда с путём остаётся командой.
// Адрес экрана с решёткой открывает экран задачи разбора или записи черновика
// тем же кликом (DK-1469, решение 4).
const MD_MENTION = /(^|[^\w/.-])(#[\w.-]+\/draft\/[A-Za-zА-Я][A-Za-zА-Я0-9]*-\d+(?:\/prepared\/[\w-]+)?|(?:docs\/)?(?:tasks|lld)\/[\w./-]+\.md|[A-Za-z][A-Za-z0-9]{0,7}-\d+)(?![\w-])/;

function mdText(text, into, where) {
  let rest = String(text);
  for (;;) {
    const m = where ? MD_MENTION.exec(rest) : null;
    if (!m) break;
    const at = m.index + m[1].length;
    const end = at + m[2].length;
    const addr = mentionAddr(where, m[2]);
    if (!addr) {
      // Вести некуда: чужой префикс, незнакомый документ. Упоминание остаётся
      // текстом целиком, и разбор продолжается за ним.
      into.append(document.createTextNode(rest.slice(0, end)));
      rest = rest.slice(end);
      continue;
    }
    if (at) into.append(document.createTextNode(rest.slice(0, at)));
    into.append(mdGo(m[2], addr));
    rest = rest.slice(end);
  }
  if (rest) into.append(document.createTextNode(rest));
}

// Строчная разметка: код в обратных кавычках, ссылка скобками, жирный,
// курсив и голый адрес. Разбор идёт по одному совпадению за раз, остаток
// уходит текстовым узлом.
const MD_INLINE = /`([^`]+)`|\[([^\]]+)\]\(([^)\s]+)\)|(\*\*|__)([\s\S]+?)\4|(\*|_)([\s\S]+?)\6|(https?:\/\/[^\s<>"']+)/;

// Голый адрес внутри кода: код в обратных кавычках и блоком не разбирается
// строчной разметкой (там команды и флаги, mdInline на них не идёт), но
// адрес http и https в нём открывается тапом, как и в обычном тексте. Проход
// узкий, ровно по самому адресу, остальное содержимое остаётся текстом.
const CODE_URL = /https?:\/\/[^\s<>"']+/;

function codeLinkify(into, text) {
  let rest = String(text);
  for (;;) {
    const m = CODE_URL.exec(rest);
    if (!m) break;
    if (m.index) into.append(document.createTextNode(rest.slice(0, m.index)));
    const a = el("a", "", m[0]);
    a.href = m[0];
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    into.append(a);
    rest = rest.slice(m.index + m[0].length);
  }
  if (rest) into.append(document.createTextNode(rest));
}

// Фрагмент, который человек уносит в буфер целиком: команда для знака «!» и
// текст промта. У такого стоит кнопка, остальное копируется кликом по самому
// фрагменту (развилка «взятие инлайна» задачи DK-1120, пересмотр по замечанию
// приёмки). Разводит их не длина, а форма: команда и промт это несколько слов
// через пробел, а путь, флаг и имя функции это одно слово посреди фразы, и
// кнопка у каждого такого упоминания загромождает абзац. Порога длины,
// который пришлось бы угадывать, тут нет.
function inlineCodeTaken(said) {
  return /\s/.test(said) || said.startsWith("!");
}

// Инлайн-код обратными кавычками со своим копированием: тап по кнопке пузыря
// целиком одного упоминания не берёт. Группа с кодом и кнопкой держится
// вместе при переносе строки.
function inlineCodeSpan(raw, where) {
  const said = String(raw).trim();
  // Путь документа репозитория и ID задачи это исключение: в кавычках их пишут
  // и агенты, и человек, и это имя документа или задачи, а не команда, так что
  // ссылка там ожидаема (замечание пользователя по снимку, а после DK-1120
  // жалоба на ID, ставший фрагментом копирования без дороги к задаче). Вид
  // кода при этом остаётся, ссылкой становится обёртка. Команда с ID внутри
  // («taskctl show DK-397») остаётся командой: она не одно слово.
  const named = /\.md$/i.test(said) || /^[A-Za-z][A-Za-z0-9]*-\d+$/.test(said);
  const addr = where && named ? mentionAddr(where, said) : "";
  const wrap = el("span", "mdicode");
  if (addr) {
    const code = el("code", "", raw);
    wrap.append(mdGo(code, addr));
  } else {
    const code = el("code");
    codeLinkify(code, raw);
    wrap.append(code);
  }
  if (inlineCodeTaken(said)) {
    wrap.append(copyBtn(raw));
    return wrap;
  }
  wrap.classList.add("tap");
  wrap.title = "Копировать";
  wrap.addEventListener("click", (ev) => {
    // Адрес и путь документа внутри фрагмента остаются ссылкой: клик по ней
    // открывает вкладку и в буфер ничего не кладёт.
    for (let node = ev && ev.target; node && node !== wrap; node = node.parentNode) {
      if (node.tagName === "A") return;
    }
    if (ev && ev.stopPropagation) ev.stopPropagation();
    copyInto(wrap, raw);
  });
  return wrap;
}

function mdInline(text, into, where) {
  let rest = String(text);
  for (;;) {
    const m = MD_INLINE.exec(rest);
    if (!m) break;
    if (m.index) mdText(rest.slice(0, m.index), into, where);
    if (m[1] !== undefined) {
      // Блок кода тройными кавычками сюда не попадает вовсе: он до строчного
      // разбора не доходит (своя сборка в mdRender).
      into.append(inlineCodeSpan(m[1], where));
    } else if (m[2] !== undefined) {
      into.append(mdLink(m[2], m[3], where));
    } else if (m[5] !== undefined) {
      const b = el("b");
      mdInline(m[5], b, where);
      into.append(b);
    } else if (m[7] !== undefined) {
      const i = el("i");
      mdInline(m[7], i, where);
      into.append(i);
    } else {
      into.append(mdLink(m[8], m[8], where));
    }
    rest = rest.slice(m.index + m[0].length);
  }
  if (rest) mdText(rest, into, where);
}

// Минимальный markdown реплик: заголовки, списки, код-блоки, строчный код,
// жирный и курсив, ссылки. Свой разбор без внешней библиотеки, и весь текст
// кладётся в узлы через textContent, поэтому разметка из реплики остаётся
// буквами: <script> в ответе агента виден словами, а не исполняется.
// Широкое содержимое (таблица, код) едет в своей прокрутке: страница от него
// вбок не разъезжается.
function wrapScroll(node) {
  const box = el("div", "mdscroll");
  box.append(node);
  return box;
}

// Блок кода тройными кавычками: копия всего блока одной кнопкой (граница
// задачи DK-1120, построчного взятия нет), в буфер уходит исходный текст, а
// не собранная разметка. Адрес http и https внутри становится ссылкой тем же
// узким проходом, что и у инлайн-кода; остальное содержимое (команды, флаги)
// разбор не трогает, и вид самого блока не меняется.
function mdCodeBlock(text) {
  const box = el("div", "mdcode");
  const pre = el("pre");
  codeLinkify(pre, text);
  box.append(pre);
  box.append(copyBtn(text));
  return box;
}

function mdRender(text, where) {
  const box = el("div", "md");
  const lines = String(text || "").split("\n");
  // stack это открытые списки по уровням вложенности: у каждого свой отступ,
  // вид (нумерованный или маркерами) и последний пункт, к которому цепляется
  // продолжение строки.
  const stack = [];
  let list = null;
  let para = null;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (/^\s*```/.test(line)) {
      const buf = [];
      for (i++; i < lines.length && !/^\s*```/.test(lines[i]); i++) buf.push(lines[i]);
      stack.length = 0;
      list = null;
      para = null;
      box.append(mdCodeBlock(buf.join("\n")));
      continue;
    }
    const head = line.match(/^(#{1,6})\s+(.*)$/);
    if (head) {
      stack.length = 0;
      list = null;
      para = null;
      const h = el("div", "mdh mdh" + head[1].length);
      mdInline(head[2], h, where);
      box.append(h);
      continue;
    }
    // Таблица: строка с трубами, под ней разделитель из дефисов. Разбор
    // нарочно узкий, ровно под то, что встречается в постановках; выравнивание
    // из разделителя не читается, оно тут ни на что не влияет.
    if (/\|/.test(line) && i + 1 < lines.length && /^\s*\|?[\s:-]*-[\s:|-]*$/.test(lines[i + 1])) {
      list = null;
      para = null;
      const cells = (ln) => ln.replace(/^\s*\|/, "").replace(/\|\s*$/, "").split("|");
      const table = el("table", "mdt");
      const thead = el("thead");
      const hrow = el("tr");
      for (const c of cells(line)) {
        const th = el("th");
        mdInline(c.trim(), th, where);
        hrow.append(th);
      }
      thead.append(hrow);
      table.append(thead);
      const tbody = el("tbody");
      i += 2;
      for (; i < lines.length && /\|/.test(lines[i]) && lines[i].trim(); i++) {
        const tr = el("tr");
        for (const c of cells(lines[i])) {
          const td = el("td");
          mdInline(c.trim(), td, where);
          tr.append(td);
        }
        tbody.append(tr);
      }
      i--;
      table.append(tbody);
      box.append(wrapScroll(table));
      continue;
    }
    // Цитата: полоса слева, содержимое разбирается тем же строчным разбором.
    const quote = line.match(/^\s*>\s?(.*)$/);
    if (quote) {
      list = null;
      para = null;
      const q = el("blockquote", "mdq");
      mdInline(quote[1], q, where);
      box.append(q);
      continue;
    }
    // Список: маркер или номер. Разбор помнит отступ и номер начала, потому
    // что от них зависит и вложенность, и с какой цифры список продолжится.
    // До этого нумерация всегда начиналась с единицы, вложенный список
    // сливался с внешним, а строка продолжения пункта («висячий» отступ)
    // становилась отдельным абзацем и рвала список надвое (замечание 1
    // двенадцатого круга POC).
    const item = line.match(/^(\s*)([-*+]|\d+)([.)]?)\s+(.*)$/);
    if (item && (item[3] || /[-*+]/.test(item[2]))) {
      para = null;
      const pad = item[1].replace(/\t/g, "    ").length;
      const ordered = /\d/.test(item[2]);
      const kind = ordered ? "ol" : "ul";
      // Уровень вложенности идёт по отступу: свой список на каждый новый
      // отступ, возврат к меньшему закрывает вложенные.
      while (stack.length && stack[stack.length - 1].pad > pad) stack.pop();
      let top = stack[stack.length - 1];
      if (!top || top.pad < pad || top.kind !== kind) {
        const box2 = el(kind);
        if (ordered) {
          // Нумерация продолжается с той цифры, которую написал человек:
          // список, начатый с четвёртого пункта, так и читается.
          const from = Number(item[2]);
          if (from > 1) box2.setAttribute("start", String(from));
        }
        if (top && top.pad < pad) top.li.append(box2);
        else box.append(box2);
        top = { pad, kind, box: box2, li: null };
        stack.push(top);
      }
      const li = el("li");
      // Номер строки, из которой собран пункт: по нему панель находит строку
      // варианта в блоке вопроса и вешает на неё галочку (DK-864). Разбирать
      // готовую разметку обратно в текст было бы гаданием.
      li.dataset.mdline = String(i);
      mdInline(item[4], li, where);
      top.box.append(li);
      top.li = li;
      list = top.box;
      continue;
    }
    // Продолжение пункта: строка с отступом под открытым списком принадлежит
    // последнему пункту, а не начинает абзац.
    if (stack.length && /^\s+\S/.test(line) && stack[stack.length - 1].li) {
      const li = stack[stack.length - 1].li;
      li.append(document.createTextNode(" "));
      mdInline(line.trim(), li, where);
      continue;
    }
    if (!line.trim()) {
      // Пустая строка закрывает списки: следующий список начнётся заново, и
      // нумерация в нём пойдёт со своей цифры.
      stack.length = 0;
      list = null;
      para = null;
      continue;
    }
    if (para) {
      para.append(document.createTextNode("\n"));
      mdInline(line, para, where);
      continue;
    }
    stack.length = 0;
    list = null;
    para = el("p");
    mdInline(line, para, where);
    box.append(para);
  }
  return box;
}

// Шеврон разворота: он один на все свёрнутые блоки ленты. Прежде размышления и
// блок фонового агента показывали плюс с минусом, а карточки хода шеврон, и
// одно и то же действие выглядело двумя разными (замечание пользователя).
function foldCar() {
  const car = el("span", "foldc foldar");
  car.set = (open) => {
    car.replaceChildren(icon(open ? "i-unfold" : "i-fold"));
    car.title = open ? "Свернуть" : "Раскрыть";
    car.setAttribute("aria-label", car.title);
  };
  car.set(false);
  return car;
}

// Шапка свёрнутого блока: короткая подпись, длинный хвост с обрезкой и кнопки,
// прижатые к правому краю. Одна на все свёрнутые блоки ленты, чтобы разворот и
// копирование стояли в одних и тех же местах у размышлений, ходов и вестей о
// фоновой работе, каким бы длинным ни был заголовок (замечание пользователя по
// снимку чата DK-656). Хвост пустым всё равно присутствует: он растягивается и
// прижимает кнопки вправо.
function foldHead(name, sub, copy) {
  const top = el("div", "foldh");
  top.append(el("b", "", name));
  const tail = el("span", "", sub || "");
  if (sub) tail.title = sub;
  top.append(tail);
  if (copy) top.append(copyBtn(copy));
  return top;
}

// Свёрнутый блок с разворотом по клику: заголовок остаётся строкой ленты, а
// тело раскрывается на месте. Так показываются размышления и вызовы
// инструментов, которых на экране бывает больше, чем самого разговора. copy это
// текст для кнопки копирования; без него кнопки нет.
function foldEl(cls, head, text, sub, copy) {
  const box = el("div", cls + " fold");
  const top = foldHead(head, sub, copy);
  const car = foldCar();
  top.append(car);
  const body = el("pre", "foldb", text);
  body.hidden = true;
  top.addEventListener("click", () => {
    body.hidden = !body.hidden;
    car.set(!body.hidden);
    box.classList.toggle("open", !body.hidden);
  });
  box.append(top, body);
  return box;
}

// Кнопка копирования при свёрнутом блоке: команду с выводом уносят в терминал
// целиком, и выделять их мышью из ленты неудобно. Ответ виден на самой кнопке:
// молчаливое копирование неотличимо от несработавшего.
// Копирование в буфер с откликом на самом узле: у кнопки и у фрагмента,
// который берётся кликом по себе, отклик один и тот же.
function copyInto(node, text) {
  const done = () => {
    node.classList.add("ok");
    setTimeout(() => { node.classList.remove("ok"); }, 1500);
  };
  const nav = window.navigator;
  if (nav && nav.clipboard && nav.clipboard.writeText) {
    nav.clipboard.writeText(text).then(done).catch(() => { node.classList.add("bad"); });
    return;
  }
  node.classList.add("bad");
}

function copyBtn(text) {
  const btn = el("button", "foldcp");
  btn.title = "Копировать";
  btn.setAttribute("aria-label", "Копировать");
  btn.append(icon("i-copy"));
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    copyInto(btn, text);
  });
  return btn;
}

// Кнопка разворота блока хода: содержимое в ленте обрезано парой строк, и
// длинный вывод читают, не уходя в терминал. Стрелка вниз раскрывает блок на
// всю высоту, вверх сворачивает обратно (замечание 7).
function growBtn(box) {
  const btn = el("button", "foldcp foldar");
  const mark = () => {
    const open = box.classList.contains("open");
    btn.title = open ? "Свернуть" : "Раскрыть";
    btn.setAttribute("aria-label", btn.title);
    btn.replaceChildren(icon(open ? "i-unfold" : "i-fold"));
  };
  mark();
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    box.classList.toggle("open");
    mark();
  });
  return btn;
}

// Первая строка длинного текста для заголовка свёрнутого блока: по ней видно,
// о чём он, не разворачивая.
function foldPeek(text, n) {
  const line = String(text || "").split("\n").find((l) => l.trim()) || "";
  return line.length > n ? line.slice(0, n) + "..." : line;
}

// Длительность размышлений словами: секунды до минуты, дальше минуты. Точность
// тут не нужна вовсе, нужен порядок величины.
function thinkWord(ms) {
  const sec = Math.max(1, Math.round(ms / 1000));
  if (sec < 60) return sec + " с";
  return Math.round(sec / 60) + " мин";
}

function replyEl(item) {
  if (item.role === "note") {
    // Помета продления кеша: одна короткая строка не-диалоговой формы,
    // время переписывается вместе с ней, строки не плодятся (DK-1349).
    if (item.mark === "cachekeep") {
      const when = item.time ? ", " + localTime(item.time) : "";
      return el("div", "svcline", (item.text || "продление кеша") + when);
    }
    // Служебная вставка харнеса: уведомление о фоновом агенте, слэш-команда.
    // Стоит серой строкой между репликами, а не пузырём: пузырь означает, что
    // это сказал человек, а сказал это харнес.
    // Подписанная служебка это чужая реплика, доехавшая до работающего агента
    // (диспетчер субагенту, чужая сессия): текст у неё длинный, и в ленте она
    // стоит свёрнутой строкой с подписью, разворачивается кликом.
    if (item.note) {
      // Конец фоновой работы это заголовок со сводкой, а внутри полный отчёт
      // субагента разметкой: сырым пузырём рядом он стоял вторым элементом
      // того же события (замечание пользователя по снимку).
      if (item.mark === "agent") return reportCard(item.note, item.text || "");
      // Пересказ съеденного начала разговора: несколько тысяч слов, которые
      // харнес кладёт от имени человека. В ленте он стоял пузырём человека, и
      // выглядело это так, будто человек сам написал портянку по-английски
      // (замечание пользователя). Вид у него тот же, что у прочих свёрнутых
      // блоков: заголовок, разворот кликом, кнопка копирования.
      if (item.mark === "compact") {
        return foldEl("compact", item.note, item.text || "", "", item.text || "");
      }
      return bodyCard(item.note, "", item.text || "");
    }
    return el("div", "svcline", item.text || "служебное сообщение");
  }
  if (item.role === "thinking") {
    // Размышления идут текстом, а не меткой (POC ветки poc-chat): прежде
    // сервер выбрасывал текст, и в ленте стояло «размышления свёрнуты», из
    // чего ничего не следовало. Текста может не быть вовсе (модель отдаёт
    // размышления запечатанными), и тогда в ленте стоит длительность, как
    // «Thought for 5s» в vscode: сколько агент думал, видно всегда.
    const spent = item.spent ? "Размышлял " + thinkWord(item.spent) : "Размышление...";
    if (!item.text) return el("div", "think", spent);
    return foldEl("think", spent, item.text, foldPeek(item.text, 90));
  }
  if (item.role === "toolout") {
    // Вывод без своего вызова бывает на стыке страниц истории: рисуется он той
    // же отчёркнутой строкой, что и вывод при ходе.
    return toolOutLine(item.text || "");
  }
  if (item.role === "tool") {
    return toolPair(item, null);
  }
  const turn = el("div", "turn");
  const when = item.time ? ", " + localTime(item.time) : "";
  turn.append(el("div", "th", (item.role === "user" ? "человек" : "агент") + when));
  const body = el("div", "tb");
  body.append(mdRender(item.text || "", chatFeedAt()));
  turn.append(body);
  return turn;
}

// Якорь ленты: низ держится, только когда человек и так смотрит в низ. Пока
// он читает историю выше, дописанная реплика прокрутку не трогает.
function atBottom(box) {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 60;
}

// Дописывание с сохранением взгляда: что дописано вниз, то видно сразу, если
// лента и так стояла внизу.
function keepBottom(box, was) {
  if (was) box.scrollTop = box.scrollHeight;
}

// Догрузка истории вверх: после вставки старых реплик видно то же место, что
// и до неё, поэтому меряется расстояние от низа, а не сверху. Тот же расчёт
// восстанавливает место при возврате на разговор (DK-434), а там запомненное
// расстояние бывает больше свежего хвоста, и без выравнивания по нулю лента
// встала бы выше своего собственного верха.
function keepPlace(box, tail) {
  box.scrollTop = Math.max(0, box.scrollHeight - tail);
}

// Подпись сессии в списке: узнанная задача с источником узнавания либо
// заголовок самого разговора. Разряд привязки виден словами: «ведёт» стоит на
// записи реестра чатов, «говорит о» на угадывании по транскрипту, и работой
// задачи считается только первое (DK-431). Разговор без задачи это свободный
// чат, и отчёта о том, чего дашборд про него не узнал, в подписи нет.
function sessionSign(s) {
  const title = (s.first || "").trim();
  if (s.task) return s.task + (title ? ", " + title : "");
  return title || "чат " + String(s.id || "").slice(0, 8);
}

// Привязка разговора к задаче рукой: ответ на сессию, чью задачу угадать
// нечем. Пустое значение снимает привязку, и сессия перестаёт считаться
// работой задачи (ручка DK-431).
async function bindSession(project, sid, task) {
  sayResult(task ? "привязка сессии к " + task + "..." : "снятие привязки...");
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/sessions/" + encodeURIComponent(sid) + "/task", { method: "POST", body: { task } });
  sayResult(r.body.message || r.body.error || "", !r.ok);
  if (r.ok) await refresh();
}

// Прочие сессии под словами о пустоте: работа рядом идёт, её видно списком, но
// в ленту задачи она не лезет. Список нужен ровно затем, чтобы нераспознанная
// сессия не пропадала молча.
async function listOtherSessions(project, box) {
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/sessions");
  if (!r.ok) return;
  const list = r.body.sessions || [];
  if (!list.length) return;
  box.append(el("div", "hint", "Сессии проекта:"));
  for (const s of list.slice(0, 10)) {
    box.append(el("div", "hint",
      s.id.slice(0, 8) + ", " + (s.mtime || "").slice(11, 16) + ", " + sessionSign(s)));
  }
}

// Подпись разговора в шапке панели: день и время последней записи, за ними
// дерево или ветка, в которых он шёл. Дата берётся в поясе клиента. Одного
// времени для различения мало: груминг и исполнение одной задачи идут в
// разных деревьях с разницей в минуты, и разводит их как раз дерево (DK-290).
function sessionTab(s) {
  const when = s.mtime ? localDay(s.mtime) + ", " + localTime(s.mtime) : s.id.slice(0, 8);
  const where = s.tree || s.branch || "";
  return where ? when + ", " + where : when;
}

// Сколько реплик читается при открытии: разговор открывается концом, и тянуть
// всю сессию ради последних слов незачем. Столько же подгружает прокрутка
// вверх, столько же шлёт первым делом поток (repliesDefault в sessions.go).
const CHAT_TAIL = 40;

// Страница истории: хвост открытия маленький, чтобы разговор вставал быстро, а
// назад лента ходит крупными кусками. Сорока записями история кончалась через
// пол-экрана, и прокрутка упиралась в подгрузку каждые несколько оборотов
// колеса, а у сессии их тысячи (жалоба «чат плохо листается»).
const CHAT_PAGE = 250;

// Пустая лента называется словами и на клиенте: молчащая коробка неотличима
// от оборвавшегося потока. Те же слова шлёт сервер (emptyTranscriptNote), и
// приехавшие с ответа заменяют эти.
const EMPTY_TALK = "в транскрипте пока нет реплик";

// Начало разговора тоже названо словами: без надписи попытка подгрузить
// историю у самого верха ленты неотличима от зависшего запроса (DK-434).
const FEED_START = "это начало чата";

// Пауза перед своим переподключением потока: браузерный ретрай идёт сам, и
// торопиться впереди него незачем, а упавший сервер не должен получить очередь
// переподключений со всех вкладок разом.
const streamRetry = 2000;

// Сколько лента терпит тишину потока, прежде чем дочитать хвост опросом.
// Полторы минуты длиннее любой паузы между ходами живого агента и короче
// того, что человек согласен считать зависанием.
const streamQuiet = 90000;

// Сколько реплик тянет догон: пропуск за время сна ноутбука бывает длиннее
// хвоста открытия, а лишние реплики отсеются по seq.
const repliesCatch = 200;

// Порог подгрузки: запрос уходит чуть раньше, чем взгляд дойдёт до верха
// ленты, и новые реплики успевают встать в дерево до того, как их было бы
// видно (то же на глаз, что порог низа в atBottom).
const LOAD_MARGIN = 80;

// Запас над взглядом: пока сверху меньше полутора экранов истории, лента тянет
// следующую страницу, не дожидаясь, когда человек упрётся в край. Порог в
// восемьдесят пикселей срабатывал ровно в тот момент, когда прокрутка уже
// встала.
const LOAD_AHEAD = 1.75;

// Сколько страниц лента поднимает за один заход вверх. Быстрое листание
// съедает страницу раньше, чем приедет следующая, поэтому за упором тянется
// ещё одна, но не больше: бесконечный цикл на пустом разговоре не нужен.
const LOAD_BURST = 2;

// Позиция ленты каждого разговора живёт, пока открыта вкладка, а ключом ей
// служит ID сессии. Уход с экрана и возврат восстанавливают её без похода на
// диск, поэтому не localStorage, а память вкладки (тот же выбор для панели
// чата в решении 5 LLD DK-430). Слушатель прокрутки пишет сюда на каждый
// сдвиг, а открытие ленты читает её, прежде чем решить, куда встать: вниз
// или на прежнее место. Расстояние от низа (`rest`) само по себе не годится:
// свежий заход приносит только хвост, а до ухода лента могла стоять глубже,
// после подгрузки истории. Без глубины (числа поднятых страниц) место мерилось бы против
// чужой, куда меньшей ленты, и клампилось бы к нулю (замечание ревью
// DK-434).
const feedPlace = new Map();

function sessionURL(project, sid) {
  return "/api/projects/" + encodeURIComponent(project) +
    "/sessions/" + encodeURIComponent(sid);
}

// Лента разговора одним куском на оба экрана (DK-371). До неё экран агента и
// чат цели держали по своей копии разбора реплик, стрима и пагинации, и всякая
// правка ленты делалась дважды. Параметры называют разницу: адрес источника
// (проект и сессия), размер хвоста, отбор и разметка реплики, коробка ленты и
// коробка прокрутки, когда лента лежит внутри чужой.
//
// Устройство одно на оба экрана: хвост приезжает обычным ответом, дальше
// дострение потоком с отсевом по seq (свой хвост поток шлёт заново), а
// история подгружается сама, от прокрутки вверх, через ?before=, и
// пересобирает ленту (DK-434: кнопка «раньше» была костылём и мешала, вместо
// неё видна только надпись начала разговора, когда раньше правда нечего
// показать). Лента считается целиком, а перерисовывается по месту:
// разделители дней зависят от соседей, и догруженная история переставляет их
// сама собой, но реплика с прежним ключом и отпечатком остаётся тем же узлом,
// поэтому приход снизу разговор не дёргает. Взгляд держится якорем: у нижнего
// края лента остаётся у нижнего края, а из истории её вниз не бросает, потому
// что мерится расстояние до низа; тем же якорем лента встаёт на прежнее место
// при возврате на разговор (feedPlace). Если до ухода была подгрузка вверх,
// перед этим тем же движением, что и от прокрутки, досбирается та же глубина
// истории, иначе высота свежего хвоста меньше прежней, и якорь мимо места.
async function wireFeed(project, sid, opts) {
  // Поколение приходит от того, кто ленту поднял: у панели разговора оно своё,
  // и перерисованный рядом экран её не гасит.
  const era = opts.era || (() => liveGen);
  const gen = era();
  const scroll = opts.scroll;
  const keep = opts.talk || (() => true);
  const tail = opts.tail || CHAT_TAIL;
  const page = opts.page || CHAT_PAGE;
  // Возврат в открытый разговор поднимает ленту на её же узлах: записи стоят,
  // где стояли, и приехавшая дельта дописывается по ключам (sync ниже). Прежде
  // лента чистилась тут всегда, и вернувшийся человек смотрел на пустоту, пока
  // едет ответ сервера.
  const had = opts.keep ? opts.box.querySelector(".feed-start") : null;
  const list = opts.keep ? opts.box.querySelector("." + (opts.list || "mlist")) : null;
  const atStart = had || el("div", "feed-start", FEED_START);
  if (!had) atStart.hidden = true;
  const box = list || el("div", opts.list || "");
  if (!had || !list) opts.box.replaceChildren(atStart, box);
  // Местные пузыри стоят в этом же скролле после транскрипта (DK-1379):
  // собственный контейнер, а не строка в общем списке, потому что sync
  // стирает лишних детей списка с конца, и строка пузыря уходила бы первой
  // при каждой перерисовке транскрипта. Сборка ленты контейнер не трогает.
  if (opts.local && opts.box.children[opts.box.children.length - 1] !== opts.local) {
    opts.box.append(opts.local);
  }

  // Снятая лента помечает себя сама, а не только общим списком остановок:
  // поток поднимается после ответа сервера, и уход с ленты застаёт кусок на
  // await. Без пометки переключение на соседний разговор оставляло бы позади
  // ленту, которая откроет поток уже после того, как её закрыли.
  const live = { closed: false, es: null };
  opts.live.push(() => {
    live.closed = true;
    if (live.es) live.es.close();
  });
  const gone = () => live.closed || gen !== era();

  const talk = [];
  // Своё место в ленте у записи одно и то же от заезда к заезду: ключ
  // «источник:номер в файле». Номер в слитой ленте (seq) плывёт, потому что
  // боковые журналы растут, и пагинация по нему давала нахлёсты и дыры.
  // shown держит уже показанное: и хвост потока, и догон присылают то же самое
  // по второму разу.
  const shown = new Set();
  let firstKey = null;
  // Сколько страниц истории поднято сверх хвоста: по этому числу лента
  // возвращается на прежнюю глубину, вернувшись к разговору.
  let pages = 0;
  let atFirst = false;
  // Пустая строка тут не «возьми умолчание», а «плашки не надо вовсе»: у
  // ленты чата пустота говорит сама за себя.
  let empty = opts.empty === undefined ? EMPTY_TALK : opts.empty;
  let loadingOlder = false;
  // Надпись начала горит, только когда раньше правда нечего показать: пока
  // лента пуста или ещё не упёрлась в начало разговора, надпись не видна.
  // Начало называет сервер: своих номеров у клиента больше нет.
  const updateStart = () => { atStart.hidden = !atFirst; };
  updateStart();
  // Запись уже в ленте: ключ приходит с сервера, а у старого ответа без ключа
  // остаётся номер, и тогда отсев идёт по нему.
  const fresh = (item, historic) => {
    const key = itemKey(item);
    // Одна обновляемая отметка продления кеша: новое содержимое переписывает
    // прежнее, строки не плодятся ни на каждый пинг, ни на заход обновления
    // (DK-1349, замечание приёмки 1). Страница истории живую помету не
    // вытесняет: иначе подгрузка вверх возвращает старую отметку вместо
    // последнего продления (замечание ревью).
    if (item.mark === "cachekeep") {
      if (historic) {
        for (let i = talk.length - 1; i >= 0; i--) {
          if (talk[i].mark === "cachekeep") {
            shown.delete(key);
            return false;
          }
        }
      }
      for (let i = talk.length - 1; i >= 0; i--) {
        if (talk[i].mark === "cachekeep") {
          shown.delete(itemKey(talk[i]));
          talk.splice(i, 1);
        }
      }
      shown.delete(key);
      shown.add(key);
      return true;
    }
    if (shown.has(key)) return false;
    shown.add(key);
    return true;
  };

  // Реплика человека приходит двумя источниками сразу: журналом отправленного
  // (её пишет сам дашборд, чтобы её видели все открытые экраны) и эхом из
  // транскрипта, когда клиент агента до неё дошёл. Пришедшее эхо вытесняет
  // запись журнала: сверка по тексту, своего идентификатора у реплики в
  // транскрипте нет.
  const isSaid = (item) => String((item && item.key) || "").startsWith("said-");
  const dropSaid = (item) => {
    if (!item || item.role !== "user" || (!item.text && !item.selection && !item.proposal) || isSaid(item)) return;
    for (let i = talk.length - 1; i >= 0; i--) {
      if (isSaid(talk[i]) && sameSay(talk[i].wire || talk[i].text, item.wire || item.text)) talk.splice(i, 1);
    }
  };
  // Запись журнала, уже стоящая в ленте, второй раз не встаёт. Дорог у неё
  // две: та же запись под другим ключом (поток и обычный ответ считали номера
  // по-разному) и эхо из транскрипта, приехавшее раньше журнала. Обе давали
  // одну реплику двумя пузырями, и уходил дубль только с полной пересборкой
  // ленты (жалоба пользователя: «задублировалось, потом чат обновился и
  // дубляж пропал»).
  const seenSaid = (item) => {
    if (!item || !isSaid(item)) return false;
    const at = String(item.time || "");
    for (const it of talk) {
      if (it.role !== item.role) continue;
      if (isSaid(it)) {
        if (String(it.time || "") === at && sayNorm(it.wire || it.text) === sayNorm(item.wire || item.text)) return true;
        continue;
      }
      if (item.role === "user" && sameSay(it.wire || it.text, item.wire || item.text)) return true;
    }
    return false;
  };

  // Приписка сверху (страница истории) двигает всё содержимое вниз, и держать
  // место надо расстоянием до низа. Приписка снизу высоту выше взгляда не
  // трогает, и там держится сам scrollTop: мерка «до низа» уводила взгляд на
  // высоту пришедшего, и читающий историю терял строку с каждой записью агента
  // (жалоба пользователя).
  let prepending = false;
  const draw = () => {
    const bottom = atBottom(scroll);
    const rest = scroll.scrollHeight - scroll.scrollTop;
    const top = scroll.scrollTop;
    const visible = talk.filter((item) => !proposalConfirmation(item));
    const subs = feedSubs(visible);
    const thread = feedThread(subs);
    const marks = feedMarks(visible).map((m, i) => (m + " " + subs[i]).trim());
    // Склеенная пара это одна запись с одним кружком: верхний кусок нити ей
    // достаётся от первой записи пары, нижний от второй. Метки нити едут
    // отдельным полем, а не частью подписи записи: подпись сравнивают при
    // сборке, а цвет соседа меняется и там, где сама запись не тронута, и
    // запись от этого пересобиралась бы вхолостую (сторож feed_shared).
    const threadOf = (a, b) => {
      const out = [];
      if (thread[b].includes("to-deleg")) out.push("to-deleg");
      if (thread[a].includes("ti-deleg")) out.push("ti-deleg");
      return out.join(" ");
    };
    if (!visible.length) {
      sync(box, empty ? [{ key: "empty", sign: empty, make: () => el("div", "empty", empty) }] : []);
      if (opts.onFeed) opts.onFeed(talk);
      return;
    }
    const items = [];
    let day = "";
    for (let i = 0; i < visible.length; i++) {
      const item = visible[i];
      if (opts.days) {
        const key = localDayKey(item.time);
        if (key && key !== day) {
          items.push({ key: "day-" + key, sign: key, make: () => dayEl(localDay(item.time)) });
          day = key;
        }
      }
      // Пометка ленты рисуется разделителем, тем же приёмом, что и граница
      // дня: смена модели это не чья-то реплика, а рубеж в разговоре, и
      // пузырь для неё был бы враньём. Приезжает пометка журналом разговора,
      // поэтому она переживает и перерисовку панели, и перезагрузку страницы.
      if (item.role === "mark") {
        items.push({
          key: itemKey(item),
          sign: "mark|" + item.text,
          make: () => markEl(item.text),
        });
        continue;
      }
      // Вывод инструмента идёт следом за своим вызовом и рисуется вместе с
      // ним одной карточкой: два блока подряд про один и тот же ход распухали
      // ленту вдвое (замечание 1). Склейку делает лента, а не разбор: сервер
      // отдаёт записи как они лежат в транскрипте, и пагинация назад не должна
      // зависеть от того, попал ли вывод в ту же страницу, что вызов.
      // Записи субагента идут той же лентой, что и свои: свёрнутый блок с
      // заголовком и счётом ходов был нашей выдумкой, а человек просил видеть
      // работу агента так же, как её видно в vscode. Принадлежность помечена
      // скромно: отступ с полосой слева и точка с подсказкой, чей это ход.
      const next = visible[i + 1];
      if (item.role === "tool" && !item.app && next && next.role === "toolout" && opts.pair &&
        item.sub === next.sub) {
        const mark = (marks[i] + " " + marks[i + 1]).trim();
        items.push({
          key: itemKey(item),
          thread: threadOf(i, i + 1),
          sign: [item.role, item.time, item.text, next.text, item.sub || "", next.fail,
            mark].join("|"),
          make: () => feedRow(safePair(opts.pair, item, next), item, next, mark),
        });
        i++;
        continue;
      }
      items.push({
        key: itemKey(item),
        thread: threadOf(i, i),
        sign: [item.role, item.time, item.text, item.sub || "", item.fail, marks[i], item.app ? JSON.stringify(item.app) : ""].join("|"),
        make: () => feedRow(safeItem(opts.item, item), item, null, marks[i]),
      });
    }
    feedThreadPaint(sync(box, items), items);
    if (bottom) keepBottom(scroll, true);
    else if (prepending) keepPlace(scroll, rest);
    else scroll.scrollTop = top;
    // Лента перерисована, и тут же сверяется всё, что панель держит своим:
    // местный пузырь отправки снимается той же перерисовкой, которой его
    // копия встала из ленты. Сверка идёт по всему содержимому ленты, а не по
    // одной приехавшей записи: записи доезжают четырьмя дорогами, и всякая,
    // что кладёт реплику мимо разбора приехавшего куска (страница истории,
    // пересборка догоном), оставляла пузырь висеть вторым экземпляром.
    if (opts.onFeed) opts.onFeed(talk);
  };

  // Подгрузка вверх: раньше её звала кнопка, теперь зовёт прокрутка, а тело
  // осталось тем же, включая якорь через draw(). Флаг не пускает второй
  // запрос, пока висит первый: прокрутка у самого верха шлёт событие на
  // каждый пиксель.
  const loadOlder = async () => {
    if (loadingOlder || firstKey === null || atFirst) return;
    loadingOlder = true;
    const older = await api(sessionURL(project, sid) +
      "?before=" + encodeURIComponent(firstKey) + "&n=" + page);
    loadingOlder = false;
    if (gone() || !older.ok) return;
    const items = older.body.items || [];
    // Отсев по ключу тут не украшение: страницы истории приходят с сервера,
    // который каждый раз собирает ленту заново, и запись с края страницы
    // приезжала вторым разом.
    const add = items.filter((it) => fresh(it, true) && keep(it) && !seenSaid(it));
    if (items.length) {
      firstKey = itemCursor(items[0]);
      pages += 1;
    }
    atFirst = Boolean(older.body.start);
    talk.unshift(...add);
    prepending = true;
    draw();
    prepending = false;
    updateStart();
  };

  // Возврат глубже хвоста: свежий заход приносит только хвост (CHAT_TAIL), а
  // до ухода лента могла стоять дальше, после одной или нескольких подгрузок.
  // Без досбора той же глубины прежнее место мерилось бы против чужой, куда
  // меньшей высоты, и клампилось бы к нулю (замечание ревью DK-434). Подъём
  // истории не держит открытие: он идёт после того, как хвост уже показан и
  // поток открыт, поэтому открытию хвостом не мешает. Если подгрузка не даёт
  // прогресса (сеть отказала, гонка), цикл не крутится вхолостую и встаёт на
  // ту глубину, которую успел набрать.
  // Досбор истории при возврате на разговор это та же приписка сверху: место
  // держится расстоянием до низа, как и при обычной подгрузке.
  const restorePlace = async (place) => {
    while (!gone() && pages < (place.pages || 0) && !atFirst) {
      const was = pages;
      await loadOlder();
      if (pages === was) break;
    }
    if (gone()) return;
    keepPlace(scroll, place.rest);
  };

  // Начальный экран дорисовывается не за один заход: миниатюры вложений
  // догружаются картинками, большие блоки работы субагента меряются браузером
  // позже, разметка переставляет высоту. Прокрутка при этом уже выставлена, и
  // всякая дорисовка сдвигает содержимое из-под неё: визуально лента
  // «прыгает вверх» ровно на выросшую высоту. Держит её одна точка: пока
  // человек сам не крутанул, место переставляется заново после каждой
  // дорисовки (замечание про холодное открытие).
  let hold = null;
  const applyHold = () => {
    if (!hold || gone()) return;
    if (hold.rest === null) scroll.scrollTop = scroll.scrollHeight;
    else keepPlace(scroll, hold.rest);
  };
  // Удержание кончается либо жестом человека, либо своим сроком: дорисовки
  // начального экрана укладываются в него с запасом, а держать позицию вечно
  // значило бы отнять прокрутку.
  const HOLD_MS = 2500;
  const dropHold = () => {
    hold = null;
    for (const name of ["wheel", "touchstart", "pointerdown", "keydown"]) {
      scroll.removeEventListener(name, dropHold);
    }
  };
  const holdPlace = (rest) => {
    hold = { rest: rest === undefined ? null : rest };
    for (const name of ["wheel", "touchstart", "pointerdown", "keydown"]) {
      scroll.addEventListener(name, dropHold);
    }
    // Дорисовка картинки события прокрутки не шлёт, поэтому ловится её load;
    // событие не всплывает, и слушатель ставится на перехвате.
    scroll.addEventListener("load", applyHold, true);
    for (const ms of [30, 120, 350, 800, 1600, HOLD_MS]) setTimeout(applyHold, ms);
    setTimeout(dropHold, HOLD_MS);
    opts.live.push(dropHold);
  };

  // Место ленты пишется на каждый сдвиг прокрутки: и для будущего возврата к
  // этому разговору, и как повод подгрузить историю, когда взгляд подошёл к
  // верху. Глубина (число поднятых страниц) едет вместе с местом: без неё возврат не знает,
  // сколько истории досбирать до прежней высоты. Коробка прокрутки переживает
  // переключение вкладок разговора (тот же tp.body у соседних сессий), поэтому
  // слушатель снимается сам при уходе с ленты, иначе он копился бы с каждым
  // переключением.
  // Запас над взглядом меряется экранами коробки, а не пикселями: на телефоне
  // и на широком мониторе «полтора экрана» это разная высота, а ощущение одно.
  const ahead = () => Math.max(LOAD_MARGIN, Math.round((scroll.clientHeight || 0) * LOAD_AHEAD));
  // Подъём истории идёт с запасом и в несколько страниц: одна страница на
  // быстром листании кончается раньше, чем приедет следующая, и прокрутка
  // упиралась в край. Заход один, повторные вызовы он проглатывает сам.
  let filling = false;
  const fillAbove = async () => {
    if (filling || gone()) return;
    filling = true;
    try {
      for (let i = 0; i < LOAD_BURST; i++) {
        if (gone() || atFirst || scroll.scrollTop >= ahead()) return;
        const was = pages;
        await loadOlder();
        if (pages === was) return;
      }
    } finally {
      filling = false;
    }
  };

  const onScroll = () => {
    if (gone()) return;
    feedPlace.set(sid, { bottom: atBottom(scroll), rest: scroll.scrollHeight - scroll.scrollTop, pages });
    if (scroll.scrollTop < ahead()) fillAbove();
  };
  scroll.addEventListener("scroll", onScroll);
  opts.live.push(() => scroll.removeEventListener("scroll", onScroll));

  const first = await api(sessionURL(project, sid) + "?n=" + tail).catch((err) => {
    if (!opts.readonly) throw err;
    return { ok: false, body: { error: "Не удалось прочитать ленту" } };
  });
  if (gone()) return;
  if (first.ok) {
    const items = first.body.items || [];
    if (items.length) firstKey = itemCursor(items[0]);
    atFirst = Boolean(first.body.start);
    for (const item of items) {
      if (!fresh(item)) continue;
      if (!keep(item)) continue;
      if (seenSaid(item)) continue;
      dropSaid(item);
      talk.push(item);
      // Начальный хвост проходит через тот же onItem, что поток и догон:
      // эхо-сверка снимает местный пузырь той же перерисовкой, которой его
      // копия встаёт из транскрипта. Без этого пузырь, переживший пересборку
      // панели, стоял дублем под своей же репликой до следующего события
      // ленты (снимок пользователя с двумя «вы, 14:03»).
      if (opts.onItem) opts.onItem(item);
    }
    if (first.body.note) empty = first.body.note;
  }
  if (opts.readonly) {
    const hasTranscript = first.ok && Array.isArray(first.body.items);
    const confirmedEmpty = first.status === 404 || (hasTranscript && !first.body.items.length);
    if (!hasTranscript) empty = first.body.error || "Не удалось прочитать ленту";
    if (confirmedEmpty && opts.onEmpty) {
      opts.onEmpty();
      return;
    }
  }
  // Открытие хвостом: последние слова разговора видны сразу, листать вниз от
  // начала сессии не приходится. Место встаёт по памяти этого разговора
  // (DK-434): конец, если разговор открывается впервые или стоял внизу,
  // иначе прежнее место из feedPlace, а если оно стояло дальше хвоста, перед
  // этим досбирается та же глубина (restorePlace), не дожидаясь жеста
  // прокрутки.
  draw();
  const place = feedPlace.get(sid);
  if (place && !place.bottom) restorePlace(place);
  else scroll.scrollTop = scroll.scrollHeight;
  updateStart();
  holdPlace(place && !place.bottom ? place.rest : null);
  if (opts.readonly) return;

  // Пропущенное дочитывается запросом, а не потоком: поток шлёт только новое,
  // и всё, что случилось между обрывом и переподключением, до ленты не доедет
  // никогда. Ровно это и видел человек после сна ноутбука: вкладку браузер
  // задушил, поток умер, а вернувшаяся страница показывала ленту такой, какой
  // она была двадцать минут назад, и лечилось это только F5.
  //
  // Догон просит хвост целиком (repliesCatch), а не одни пропущенные записи, и
  // сшивается с лентой по месту, а не приклеивается к её концу. Место сшивки
  // это последняя запись куска, которая уже стоит в ленте: всё после неё
  // новое, всё до неё либо уже показано, либо история глубже открытого окна.
  // Без этой сшивки возврат к вкладке выкладывал под последнюю реплику весь
  // хвост из ста шестидесяти старых записей, и человек видел в чате разговор,
  // которого там быть не должно.
  let catching = false;
  const catchUp = async () => {
    if (catching || gone()) return;
    catching = true;
    try {
      const r = await api(sessionURL(project, sid) + "?n=" + repliesCatch);
      if (!r.ok || gone()) return;
      const items = r.body.items || [];
      let cut = -1;
      for (let i = items.length - 1; i >= 0; i--) {
        if (shown.has(itemKey(items[i]))) {
          cut = i;
          break;
        }
      }
      // Знакомого в куске нет вовсе: либо лента пуста, либо разговор ушёл
      // дальше, чем длина хвоста, и между показанным и приехавшим дыра.
      // Дописывать к дыре нечестно, лента пересобирается тем же куском, как
      // это сделала бы перезагрузка страницы.
      let reset = false;
      if (cut < 0 && talk.length) {
        talk.length = 0;
        shown.clear();
        pages = 0;
        firstKey = null;
        reset = true;
      }
      let added = false;
      for (let i = cut + 1; i < items.length; i++) {
        const item = items[i];
        if (!fresh(item)) continue;
        if (firstKey === null) firstKey = itemCursor(item);
        if (!keep(item)) continue;
        if (seenSaid(item)) continue;
        dropSaid(item);
        talk.push(item);
        added = true;
        if (opts.onItem) opts.onItem(item);
      }
      if (added) {
        // Начало разговора называет только пересборка: у обычного догона
        // выше ленты стоит своя история, и признак начала к ней не относится.
        if (reset) atFirst = Boolean(r.body.start);
        draw();
        updateStart();
      }
    } catch (err) {
      // Связи нет: догоняться нечем, вернётся она, вернётся и событие online.
    } finally {
      catching = false;
    }
  };

  // Поток пересоздаётся сам: EventSource ретраит только пока жив, а
  // задушенная браузером вкладка возвращается с мёртвым объектом, у которого
  // readyState навсегда CLOSED. Пересоздание идёт вместе с дочитыванием, и
  // порядок тут важен: сперва новый поток, потом догон, иначе между ними
  // осталась бы своя щель.
  const openStream = () => {
    if (gone()) return;
    if (live.es) live.es.close();
    const es = new EventSource(sessionURL(project, sid) + "?stream=1");
    live.es = es;
    // Пустая лента приходит и событием note: разговор, поднятый при пустом
    // транскрипте, называет пустоту словами, не дожидаясь первой реплики.
    es.addEventListener("note", (ev) => {
      if (talk.length) return;
      empty = ev.data;
      draw();
    });
    es.onmessage = (ev) => {
      seen = Date.now();
      const item = JSON.parse(ev.data);
      // Свой хвост поток шлёт заново, и без отсева те же реплики легли бы в
      // ленту вторым разом. Отсев по ключу, а не по номеру: номер записи
      // считается местом в слитой ленте и от заезда к заезду плывёт.
      if (!fresh(item)) return;
      if (firstKey === null) {
        firstKey = itemCursor(item);
        updateStart();
      }
      if (!keep(item)) return;
      if (seenSaid(item)) return;
      dropSaid(item);
      talk.push(item);
      draw();
      if (opts.onItem) opts.onItem(item);
    };
    es.onerror = () => {
      if (gone()) return;
      // Обрыв это не повод рвать всё: браузер ретраит сам, и второй поток
      // рядом с его попыткой удвоил бы события. Пересоздание идёт только там,
      // где ретраить уже некому, и с паузой, чтобы упавший сервер не получил
      // очередь переподключений со всех открытых вкладок.
      if (es.readyState !== 2) return;
      setTimeout(() => {
        if (gone() || live.es !== es) return;
        openStream();
        catchUp();
      }, streamRetry);
    };
  };

  // Метка последнего события потока: по ней видно, молчит он живой тишиной или
  // умер незаметно.
  let seen = Date.now();
  openStream();

  // Возврат к вкладке и вернувшаяся сеть: догоняем хвост и поднимаем поток
  // заново, если его уже некому ретраить. Спящий ноутбук и заблокированный
  // экран это ровно этот случай.
  const wake = () => {
    if (gone()) return;
    if (document.visibilityState === "hidden") return;
    if (!live.es || live.es.readyState === 2) openStream();
    seen = Date.now();
    catchUp();
  };
  document.addEventListener("visibilitychange", wake);
  window.addEventListener("online", wake);
  opts.live.push(() => {
    document.removeEventListener("visibilitychange", wake);
    window.removeEventListener("online", wake);
  });

  // Страховка на молчащий поток: сессия работает, а событий нет дольше срока,
  // значит поток умер тихо, и хвост дочитывается опросом. Без неё оставался бы
  // случай, когда вкладка всё время на виду, а связь оборвалась так, что
  // onerror не пришёл вовсе.
  const guard = pollEvery(streamQuiet, () => {
    if (gone()) return;
    if (Date.now() - seen < streamQuiet) return;
    seen = Date.now();
    if (!live.es || live.es.readyState === 2) openStream();
    catchUp();
  });
  opts.live.push(guard);
}

// tmux: сессия работы и снимок пейна через capture-pane; событийного
// источника у снимка нет, экран перечитывает его по таймеру, пока открыт
// (решение LLD).
function wireTmux(id, card, sub) {
  const row = el("div", "tmuxrow");
  const snap = el("pre", "snap");
  card.append(row, snap);
  const load = async () => {
    const r = await api("/api/tmux");
    if (!r.ok) {
      row.replaceChildren(el("span", "error", r.body.error || "tmux не отвечает"));
      snap.textContent = "";
      return;
    }
    const list = r.body.sessions || [];
    const hit = list.find((x) => x.name === "goal-" + id || x.name === "task-" + id);
    if (!hit) {
      row.replaceChildren(el("span", "empty",
        "tmux-сессия не найдена: ни goal-" + id + ", ни task-" + id +
        (r.body.note ? " (" + r.body.note + ")" : "")));
      snap.textContent = "";
      return;
    }
    row.replaceChildren();
    row.append(el("b", "", hit.name));
    row.append(el("span", "", hit.windows + " " + plural(hit.windows, "окно", "окна", "окон")));
    if (hit.created) {
      row.append(el("span", "", "создана " + new Date(hit.created * 1000).toTimeString().slice(0, 5)));
    }
    row.append(el("span", "chip c-check", LIVE_WORD.busy));
    const pr = await api("/api/tmux/" + encodeURIComponent(hit.name));
    snap.textContent = pr.ok ? (pr.body.text || "") : (pr.body.error || "");
    if (sub) sub.textContent = hit.name;
  };
  load().catch(console.error);
  agentLive.push(pollEvery(5000, load));
}

// Строка задачи по id: ищет во всех секциях доски разом, а не только в той,
// что видна фильтром. Экран агента и чат зовут её ради заголовка «Цель:»,
// когда живой работы нет и спросить не у кого (DK-296).
function boardRow(board, id) {
  for (const sec of (board && board.sections) || []) {
    for (const row of sec.rows || []) {
      if (row.id === id) return row;
    }
  }
  return null;
}

// Переписка есть только у цели: строки без заголовка «Цель:», как и id, чьей
// строки на доске не нашлось, отправкой получили бы отказ ручки. Гейт общий
// для экрана агента и чата, чтобы кнопка и прямая ссылка не разошлись снова
// (DK-296).
function isGoalRow(board, id) {
  const row = boardRow(board, id);
  return !!(row && /^Цель:/.test(row.title));
}

// Лента панели разговора по макету DK-216 («04 Переписка»): пузыри реплик с
// разделителями дней. Ход и ответы читаются из транскрипта сессии, а реплика
// человека уходит той ручкой, какую назвал сервер (решение 2 LLD DK-430).
function dayEl(date) {
  const day = el("div", "day");
  day.append(el("i"), document.createTextNode(date), el("i"));
  return day;
}

// Пометка ленты бывает с хвостом терминала: смерть сессии называет причину
// строками своей панели, и они идут под разделителем моноширинным блоком
// (DK-728). Одной строкой хвост читался бы простынёй без переносов.
function markEl(text) {
  const cut = String(text).indexOf("\n");
  if (cut < 0) return dayEl(text);
  const wrap = el("div");
  wrap.append(dayEl(String(text).slice(0, cut)), el("div", "marktail", String(text).slice(cut + 1)));
  return wrap;
}

// Отметка доставки в подписи: иконка строки как в мессенджерах и короткое
// слово рядом. Длинная причина уезжает подсказкой подписи, а не припиской
// под словами человека (DK-1328).
function stateMark(kind, word) {
  const ico = kind === "fail" ? "i-fail" : kind === "done" ? "i-done"
    : kind === "read" ? "i-checks" : "i-wait";
  const mark = el("span", "mstate m-" + kind);
  mark.append(icon(ico), el("span", "mstw", word));
  return mark;
}

// Подпись сидит внутри пузыря, справа внизу: снаружи она занимала свою строку
// на каждое сообщение и растягивала ленту вдвое (замечание 6 двенадцатого
// круга POC). Пустая подпись не рисуется вовсе. Состояние доставки стоит
// отметкой с иконкой, а причина её живёт подсказкой подписи.
function chatBubble(who, text, meta, tip, quote, mark, extra) {
  const answer = selectionMessage(text);
  if (answer) text = answer.text;
  const wrap = el("div", "msg" + (who === "вы" ? " me" : ""));
  const bb = el("div", "bb");
  // Цитата стоит первой строкой пузыря, над словами: так её ставят
  // мессенджеры, и так она читается ответом на названное.
  if (quote) bb.append(quote);
  // Упоминания задач и документов в реплике становятся ссылками, и ведут они в
  // проект этой ленты: разговор бывает чужой, а адрес на доске свой.
  bb.append(mdRender(text, chatFeedAt()));
  const said = meta ? who + ", " + meta : who;
  const foot = el("div", "mm", said);
  if (mark) foot.append(mark);
  // Служебная обвязка живёт подсказкой подписи: в пузыре ей места нет, а
  // терять её незачем (адрес доставки у реплики, ушедшей каналом панели).
  if (tip) withFull(foot, tip);
  // Копирование сообщения целиком той же кнопкой, что у блоков команд: реплику
  // уносят в редактор и в другой чат, а выделять её мышью из ленты неудобно, у
  // длинной ещё и прокрутка убегает (замечание пользователя). Кнопка стоит у
  // обоих пузырей, и своего, и агентского: причина одна и та же.
  if (String(text || "").trim()) foot.append(copyBtn(text));
  // Посторонняя кнопка подписи (снятие застрявшей реплики): встаёт последней,
  // после отметки доставки и копирования.
  if (extra) foot.append(extra);
  bb.append(foot);
  wrap.append(bb);
  return wrap;
}

function appStateWord(state) {
  return ({ inProgress: "выполняется", pendingInit: "запускается", running: "работает",
    completed: "завершено", failed: "ошибка", errored: "ошибка", declined: "отклонено",
    interrupted: "прервано", shutdown: "остановлено", notFound: "не найден", started: "запущен",
    interacted: "получил сообщение" })[state] || state || "";
}

function appToolPair(call) {
  const item = call.app.item;
  const details = [appStateWord(item.status), item.cwd || ""];
  if (item.exitCode !== null && item.exitCode !== undefined) details.push("код " + item.exitCode);
  if (item.durationMs !== null && item.durationMs !== undefined) details.push(item.durationMs + " мс");
  if (call.app.threadId) details.push(call.app.threadId);
  if (item.type === "commandExecution") {
    return bashCard("Bash", Object.assign({}, call, { text: item.command || call.note || "",
      about: details.filter(Boolean).join(", ") }), { text: item.aggregatedOutput || "", fail: call.fail });
  }
  if (item.type === "collabAgentToolCall") {
    const who = [item.tool, appStateWord(item.status), item.model, item.reasoningEffort,
      ...(item.receiverThreadIds || [])].filter(Boolean).join(", ");
    const states = Object.entries(item.agentsStates || {}).map(([id, state]) =>
      [id, appStateWord(state.status), state.message].filter(Boolean).join(": "));
    return bodyCard("Agent", who, [item.prompt || "", ...states].filter(Boolean).join("\n"));
  }
  return null;
}

// Реплика в ленте панели: слова человека и агента идут пузырями, а свёрнутый
// вызов инструмента и размышления строкой между ними. Лента тут одна на оба
// прежних экрана (решение 6 LLD DK-430): по пузырям читают разговор, по
// строкам инструментов видят, чем агент занят прямо сейчас. Прежде это
// показывала полоса tmux, у работы из чужого окна всегда пустая.
// Вызов инструмента и его вывод рисуются одной карточкой (замечание 1 седьмого
// круга POC): прежде это были два блока подряд, команда в одном и её вывод в
// другом, и лента распухала вдвое на ровном месте. Склейка идёт по соседству:
// вывод инструмента всегда стоит следом за своим вызовом.
function toolPair(call, out) {
  if (call.app && call.app.item) {
    const card = appToolPair(call);
    if (card) return card;
  }
  const name = call.tool || "инструмент";
  const args = call.args || {};
  // Каждый инструмент рисуется по-своему, как в vscode: чтение файла одной
  // строкой с диапазоном, правка диффом, команда с её выводом, остальные одной
  // строкой с главным доводом. До этого всё сводилось к виду команды, и строка
  // «Read» показывала путь так же, как Bash показывает скрипт.
  if (name === "Read") return toolOneLine(name, readSign(call, args));
  if (name === "Edit" || name === "MultiEdit" || name === "NotebookEdit") {
    return toolDiffCard(name, fileSign(call, args), "Изменено",
      diffLines(args.old_string || "", args.new_string || args.new_source || ""));
  }
  if (name === "Write") {
    return toolDiffCard(name, fileSign(call, args), "Записано",
      addedLines(args.content || ""));
  }
  // Реплика субагенту это текст, а не команда: направления у неё нет, и блок
  // под заголовком один (замечание 8). Задание субагенту устроено так же:
  // простыня заказа лезла в ленту строкой без разворота и загромождала её
  // (замечание 10 четырнадцатого круга POC).
  // Отправка человеку в панель это реплика разговора, а не ход инструмента:
  // грумер DK-509 ответил человеку каналом, в ленте это стояло строкой
  // «Пояснение вопроса -> uds:...sock», и человек вопроса в чате не увидел
  // вовсе. Такой ход помечает сервер (human), и рисуется он обычным пузырём
  // агента. Служебное (адрес доставки и признак успеха) уходит в подсказку
  // подписи: в самом пузыре ему места нет.
  if (name === "SendMessage" && call.human) {
    return humanSend(call, out, args);
  }
  // Реплика агенту это ход с ответом, как команда: сверху сама реплика, снизу
  // подтверждение доставки. Прежде она стояла телом без ответа, а рядом ту же
  // реплику повторяла рамка из бокового журнала (жалоба пользователя).
  if (name === "SendMessage") {
    return bashCard(name, call, out, args.message || args.content || call.text || "");
  }
  if (isDeleg(call)) {
    const who = args.subagent_type || "";
    const said = [call.about || "", who].filter(Boolean).join(", ");
    return bodyCard(name, said, args.prompt || call.text || "");
  }
  if (name !== "Bash") return toolOneLine(name, call.about || call.note || "");
  if (!out && String(call.key || "").startsWith("app:") && call.note && call.text) {
    return bashCard(name, Object.assign({}, call, { text: call.note }), { text: call.text, fail: call.fail });
  }
  return bashCard(name, call, out);
}

// humanSend рисует пузырь агента из хода отправки в панель. Текст берётся из
// самого сообщения, а служебная обвязка становится подсказкой подписи: адрес
// доставки и ответ канала человеку не нужны, но и терять их незачем.
function humanSend(call, out, args) {
  const text = args.message || args.content || call.text || "";
  const said = ["доставка " + (args.to || args.recipient || "каналом сессий"),
    out && out.text ? out.text : ""].filter(Boolean).join("; ");
  return chatBubble("агент", text, "каналом панели", said,
    call.quote ? quoteEl(call) : null);
}

// Ход командой: заголовок с пояснением и блок из двух строк, вход и выход со
// стрелками. Копирование одно, при команде.
function bashCard(name, call, out, lead) {
  const cmd = lead || call.note || foldPeek(call.text || "", 200);
  const said = out && out.text ? out.text : "";
  const box = el("div", "trow2");
  const head = el("div", "thline");
  head.append(el("b", "", name));
  head.append(el("span", "tabout", call.about || ""));
  box.append(head);
  const body = el("div", "tbox");
  const top = toolLine("i-in", "tin");
  const line = el("span", "tcmd", cmd);
  line.title = cmd;
  top.append(line);
  top.append(growBtn(body));
  top.append(copyBtn((call.text || "") + (call.text && said ? "\n" : "") + said));
  body.append(top);
  if (said) body.append(toolOutLine(said));
  box.append(body);
  return box;
}

// Блок завершения фоновой работы: заголовок с сутью и свёрнутый отчёт внутри.
// Отчёт это обычный текст агента, и рисуется он разметкой, как реплика, а не
// сырой простынёй в моноширинном блоке. Шапка собирается общим сборщиком:
// подпись до двоеточия стоит жирным, сводка после него уходит в хвост с
// обрезкой, а копирование и разворот прижаты справа, как у прочих блоков.
function reportCard(head, text) {
  const box = el("div", "svc fold");
  const cut = head.indexOf(": ");
  const name = cut < 0 ? head : head.slice(0, cut);
  const sub = cut < 0 ? "" : head.slice(cut + 2);
  const top = foldHead(name, sub, text);
  const car = foldCar();
  if (text) top.append(car);
  const body = el("div", "foldb fmd");
  if (text) body.append(mdRender(text));
  body.hidden = true;
  if (text) {
    top.addEventListener("click", () => {
      body.hidden = !body.hidden;
      car.set(!body.hidden);
      box.classList.toggle("open", !body.hidden);
    });
  }
  box.append(top, body);
  return box;
}

// Ход с одним телом: строка заголовка и под ней блок с содержимым. Стрелок
// направления тут нет вовсе: уведомление харнеса и реплика субагенту это один
// текст, разбивать его на вход и выход не на чем. Плотность и кнопки те же,
// что у блока команды (замечание 8).
function bodyCard(name, about, text) {
  const box = el("div", "trow2");
  const head = el("div", "thline");
  head.append(el("b", "", name));
  head.append(el("span", "tabout", about || ""));
  box.append(head);
  if (!text) return box;
  const body = el("div", "tbox");
  const line = el("div", "tline tout tbare");
  line.append(el("pre", "ttext", text));
  line.append(growBtn(body));
  line.append(copyBtn(text));
  body.append(line);
  box.append(body);
  return box;
}

// Ход одной строкой: имя инструмента и его главный довод. Блока под ним нет
// вовсе: у чтения файла и у поиска смотреть в ленте нечего.
function toolOneLine(name, sign) {
  const box = el("div", "trow2");
  const head = el("div", "thline");
  head.append(el("b", "", name));
  const lead = el("span", "tcmd", sign);
  lead.title = sign;
  head.append(lead);
  box.append(head);
  return box;
}

// Имя файла из пути: в ленте важно, что за файл, а не где он лежит. Полный
// путь остаётся подсказкой на самой строке.
function baseName(path) {
  const parts = String(path || "").split("/");
  return parts[parts.length - 1] || String(path || "");
}

function fileSign(call, args) {
  return baseName(args.file_path || args.path || call.note || "");
}

// Подпись чтения: файл и прочитанный кусок строками, если он назван.
function readSign(call, args) {
  const file = fileSign(call, args);
  const from = Number(args.offset || 0);
  const count = Number(args.limit || 0);
  if (!count && !from) return file;
  const start = from || 1;
  const end = count ? start + count - 1 : 0;
  return file + " (строки " + start + (end ? "-" + end : " и дальше") + ")";
}

// Дифф правки: общий кусок сверху и снизу остаётся как есть, посередине снятые
// строки и поставленные. Ничего умнее построчного сравнения тут не нужно: ход
// правки читается и так, а полный текст всегда лежит в самом файле.
function diffLines(was, now) {
  const a = String(was).split("\n");
  const b = String(now).split("\n");
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head &&
    a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  const out = [];
  for (let i = 0; i < head; i++) out.push(["ctx", a[i]]);
  for (let i = head; i < a.length - tail; i++) out.push(["del", a[i]]);
  for (let i = head; i < b.length - tail; i++) out.push(["add", b[i]]);
  for (let i = a.length - tail; i < a.length; i++) out.push(["ctx", a[i]]);
  return out;
}

// Запись файла целиком это тот же дифф, где всё поставлено заново.
function addedLines(text) {
  return String(text).split("\n").map((ln) => ["add", ln]);
}

// Сколько строк диффа видно до разворота: длинная правка иначе занимает экран
// целиком, а по ленте ходят взглядом.
const DIFF_LINES = 12;

// Карточка правки: строка «инструмент файл», подпись о том, что с файлом
// сделано, и сам дифф с подсветкой.
function toolDiffCard(name, file, said, lines) {
  const box = el("div", "trow2");
  const head = el("div", "thline");
  head.append(el("b", "", name));
  const lead = el("span", "tcmd", file);
  lead.title = file;
  head.append(lead);
  box.append(head);
  if (!lines.length) return box;
  box.append(el("div", "tsaid", said));
  const diff = el("div", "tdiff");
  for (const [kind, text] of lines) {
    diff.append(el("div", "dline d-" + kind, text === "" ? " " : text));
  }
  box.append(diff);
  if (lines.length > DIFF_LINES) {
    diff.classList.add("cut");
    const more = el("button", "submore", "показать целиком, строк " + lines.length);
    more.addEventListener("click", (ev) => {
      ev.stopPropagation();
      diff.classList.remove("cut");
      more.hidden = true;
    });
    box.append(more);
  }
  return box;
}

// Строка блока: направление стрелкой в первой колонке, дальше своё содержимое.
function toolLine(ico, cls) {
  const line = el("div", "tline " + cls);
  const mark = el("span", "tico");
  mark.append(icon(ico));
  line.append(mark);
  return line;
}

// Вывод хода: та же строка со стрелкой влево. Обрезка до пары строк живёт в
// стилях, а не в тексте: полный вывод остаётся в разметке, и его по-прежнему
// можно выделить и скопировать.
function toolOutLine(text) {
  const line = toolLine("i-out", "tout");
  line.append(el("pre", "ttext", text));
  return line;
}

// Приложенное выделение свёрнутым блоком при пузыре: развернуть по клику.
// Простыня постановки в ленте закрыла бы собой сам разговор.
function selFold(file, text) {
  return foldEl("selq", "выделение", text, file, text);
}

function pickFold(screen, text) {
  return foldEl("selq", "место экрана", text, screen, text);
}

// Свёрнутый фрагмент при пузыре: полное содержимое лежит файлом на машине, и
// лента тянет его ручкой вложений при первом развороте. До разворота в ленте
// стоит только имя файла: текст вставки закрывал бы собой разговор, как и
// простыня выделения. Копирование появляется вместе с текстом: фрагмент
// уносят в редактор целиком.
function fragFold(path) {
  const box = el("div", "selq fragq fold");
  const top = foldHead("фрагмент", baseName(path), "");
  const car = foldCar();
  top.append(car);
  const body = el("pre", "foldb", "");
  body.hidden = true;
  top.addEventListener("click", () => {
    body.hidden = !body.hidden;
    car.set(!body.hidden);
    box.classList.toggle("open", !body.hidden);
    if (body.hidden || body.dataset.got) return;
    body.textContent = "читаю файл...";
    fetchClip(path).then((text) => {
      body.dataset.got = "1";
      body.textContent = text;
      top.append(copyBtn(text));
    }).catch((err) => {
      body.textContent = "фрагмент не прочитался: " + err;
    });
  });
  box.append(top, body);
  return box;
}

// Блок работы субагента: заголовок с подписью и счётом ходов, внутри та же
// лента. Свёрнут по умолчанию, разворачивается кликом; последняя строка видна
// в заголовке, чтобы по ней было видно, чем субагент занят прямо сейчас.
// Пояс безопасности ленты: сборка одной записи не должна ронять всю ленту.
// Битая или незнакомая запись рисуется заглушкой, остальные встают как ни в чём
// не бывало, а причина уходит в консоль (регресс тринадцатого круга POC: пустой
// чат вместо разговора).
function safeItem(make, item) {
  try {
    return make(item);
  } catch (err) {
    console.error("запись ленты не отрисовалась", err);
    return el("div", "svcline", "запись не отрисовалась");
  }
}

function safePair(make, call, out) {
  try {
    return make(call, out);
  } catch (err) {
    console.error("карточка инструмента не отрисовалась", err);
    return el("div", "svcline", "запись не отрисовалась");
  }
}

// Цитата ответа. Механика «ответ на сообщение» решается так же, как в
// мессенджерах: узкой строкой внутри самого пузыря, а не полосой над полем
// ввода. Пару «реплика человека -> первый текстовый пузырь агента после неё»
// считает сервер, панель рисует готовое (поля quote, quoteKey, quoteMany).
//
// Лента, в которую ведёт цитата: разговор на экране один, и ссылка на его
// ленту нужна обработчику нажатия, живущему в пузыре.
let chatFeedBox = null;

// Подъём живого у собранной панели: её отдаёт chatPanel наружу, а слот пула
// держит его при себе и зовёт, когда человек возвращается в этот разговор.
let chatArm = null;

// Переподъём кольца в шапке, тем же порядком: опрос кольца живёт в chatLive и
// умирает любым уходом из разговора, а возврат из пула поднимает живое панели.
// Без этой памяти кольцо замирало в состоянии ухода: работа давно кончилась, а
// кружок крутился с оставшимися пунктами до обновления страницы (бага
// пользователя).
let chatRingArm = null;

// Сколько горит подсветка исходной реплики после перехода по цитате.
const QUOTE_LIT = 1000;

// quoteEl это строка цитаты в пузыре ответа: кусок реплики человека с
// обрезкой, нажатие ведёт к ней в ленте и подсвечивает её на секунду.
function quoteEl(item) {
  const said = String(item.quote || "");
  const box = el("div", "qref");
  box.append(el("span", "qbar"));
  box.append(el("span", "qtext", said));
  const many = item.quoteMany ? "; реплик было несколько, показана последняя" : "";
  box.title = "Ответ на: " + said + many;
  box.setAttribute("role", "button");
  box.setAttribute("aria-label", box.title);
  box.addEventListener("click", (ev) => {
    ev.stopPropagation();
    const node = chatFeedBox && item.quoteKey ? findKey(chatFeedBox, "k-" + item.quoteKey) : null;
    if (!node) return;
    node.scrollIntoView({ block: "center" });
    // Подсветка гаснет сама: она отвечает на вопрос «куда меня увели», и
    // держать её дольше секунды значит красить ленту без повода.
    if (node.classList) {
      node.classList.add("lit");
      setTimeout(() => { node.classList.remove("lit"); }, QUOTE_LIT);
    }
  });
  return box;
}


// Ключ записи в ленте: устойчивый ключ сервера («источник:номер в файле»),
// а у ответа без него старый номер. По этому же ключу лента отсеивает
// повторы и просит следующую страницу истории.
function itemKey(item) {
  return item.key ? "k-" + item.key : "seq-" + item.seq;
}

// Одна и та же реплика человека доезжает до ленты двумя дорогами: журналом
// отправленного (его пишет сам дашборд) и эхом из транскрипта. Сверять их
// точным совпадением строк нельзя: по дороге к транскрипту реплика обрастает
// рамкой канала и приписками заказа, а пробелы с переводами строк меняет и
// клиент, и разбор. Поэтому сверка идёт по нормализованному сырому тексту, а
// не по тому, что видно в ленте: показанное собрано разметкой, и сравнивать
// его с отправленным значит сравнивать разное.
function sayNorm(text) {
  return String(text === undefined || text === null ? "" : text).replace(/\s+/g, " ").trim();
}

function sameSay(a, b) {
  const x = sayNorm(a);
  const y = sayNorm(b);
  if (!x || !y) return false;
  return x === y || x.endsWith(y) || y.endsWith(x);
}

// То же самое, но как его понимает сервер: ключ записи либо старый номер.
// Этим значением лента и просит следующую страницу истории.
function itemCursor(item) {
  return item.key ? String(item.key) : String(item.seq);
}

// Строка ленты на общей вертикальной линии: слева тонкая серая нить через весь
// разговор, на ней кружок против первой строки записи. Так ход работы читается
// сверху вниз одной колонкой, как в vscode. Цвет кружка говорит об исходе:
// серый у нейтральных записей, зелёный у сделанного инструментом, красный у
// упавшего. Запись субагента стоит на той же нити, но глубже: работа чужая, а
// хронология общая.
// Границы работы в ленте: вертикальная линия связывает события одной работы и
// рвётся, когда работа сделана. Реплика человека начинает группу, финальный
// текст агента её закрывает, а между группами остаётся щель. Сплошная нить
// через весь разговор читалась одной бесконечной работой, и глазом было не
// найти, где кончился один заход и начался другой (замечание пользователя).
//
// Финальный текст это последний текст агента до следующей реплики человека:
// пока агент ходит инструментами, работа идёт, и рвать нить рано. Не сказавшая
// ни слова группа (агент ещё работает) не закрывается вовсе.
function feedMarks(list) {
  const marks = list.map(() => "");
  let start = -1;
  const close = (upto) => {
    for (let j = upto; j > start; j--) {
      const it = list[j];
      if (it.role === "assistant" && String(it.text || "").trim()) {
        marks[j] = (marks[j] + " gend").trim();
        return;
      }
    }
  };
  for (let i = 0; i < list.length; i++) {
    if (list[i].role !== "user") continue;
    if (start >= 0) close(i - 1);
    marks[i] = (marks[i] + " gtop").trim();
    start = i;
  }
  if (start >= 0) close(list.length - 1);
  return marks;
}

// Работа субагента идёт отрезком, а не россыпью записей: начинает её вызов
// Agent, дальше боковой журнал перемежается ходами диспетчера, и кончается всё
// вестью «фоновый агент завершил работу». Кружки у обоих концов синие, они и
// есть границы работы. Нить, помеченная по одной только записи журнала,
// начиналась не с того кружка и рвалась на каждом ходе диспетчера посередине:
// «синяя нить начинается не с сообщения субагента, а со следующего сообщения и
// завершается, не доходя до блока про конец фоновой работы». Отсюда
// отрезок считается по всему списку: subtop это первая запись работы, subend
// последняя, sub всё, что между ними.
function feedSubs(list) {
  const out = list.map(() => "");
  // Вызов, ещё не подтверждённый ни одной записью журнала: субагент мог и не
  // подняться, и красить нитью один вызов нечего.
  let call = -1;
  let span = -1;
  let last = -1;
  const close = (end) => {
    if (span < 0 || end < span) return;
    for (let j = span; j <= end; j++) out[j] = "sub";
    out[span] += " subtop";
    out[end] += " subend";
    span = -1;
    call = -1;
    last = -1;
  };
  for (let i = 0; i < list.length; i++) {
    const it = list[i];
    if (it.sub) {
      if (span < 0) span = call >= 0 ? call : i;
      last = i;
      continue;
    }
    // Конец работы диспетчер пишет своей записью, и она в отрезок входит: это
    // тот же кружок передачи, только обратной.
    if (span >= 0 && it.role === "note" && it.mark === "agent") {
      close(i);
      continue;
    }
    if (span < 0 && isDeleg(it)) call = i;
  }
  close(last);
  return out;
}

// feedThread красит нить между кружками. Отрезок это промежуток от кружка
// записи до кружка следующей, и цвет у него один: синий, пока идёт работа
// субагента, общий во всё остальное время. У записи от этого два куска нити,
// верхний от прошлого отрезка и нижний от своего, и меняются они ровно на
// кружке. Считать это в стилях нечем: соседей знает только лента, а класса
// «предыдущая была такой-то» в CSS нет.
function feedThread(subs) {
  // Отрезок subend это последний кружок работы: ниже него нить уже общая.
  const deleg = subs.map((m) => m.includes("sub") && !m.includes("subend"));
  return subs.map((_, i) => {
    const marks = [];
    if (deleg[i]) marks.push("to-deleg");
    if (i > 0 && deleg[i - 1]) marks.push("ti-deleg");
    if (i === 0) marks.push("thead");
    if (i === subs.length - 1) marks.push("ttail");
    return marks.join(" ");
  });
}

// feedThreadPaint красит нить по собранной ленте. Классы ставятся после сборки,
// а не при рождении записи: цвет зависит от соседей, а соседи меняются и от
// подгруженной страницы истории, и от новой записи в конце. Края ленты
// считаются тут же: выше первого кружка и ниже последнего нити нет.
function feedThreadPaint(shown, items) {
  const rows = [];
  for (let i = 0; i < shown.length; i++) {
    const node = shown[i];
    const marks = " " + ((items[i] && items[i].thread) || "") + " ";
    for (const cls of ["to-deleg", "ti-deleg"]) {
      node.classList.toggle(cls, marks.includes(" " + cls + " "));
    }
    if (String(node.className || "").split(" ").includes("frow")) rows.push(node);
  }
  for (let i = 0; i < rows.length; i++) {
    rows[i].classList.toggle("thead", i === 0);
    rows[i].classList.toggle("ttail", i === rows.length - 1);
  }
}

function feedRow(node, item, out, mark) {
  const row = el("div", "frow r-" + (item.role || "") +
    (mark ? " " + mark : ""));
  const dot = el("span", "fdot " + dotKind(item, out));
  if (item.sub) {
    dot.title = "субагент: " + item.sub;
    dot.setAttribute("aria-label", dot.title);
  }
  // Класс тут свой, не общий fbody: тем именем зовётся тело панели файла, и
  // от него строка ленты получала чужие поля в 14 и 18 пикселей. Отсюда и
  // расходились кружки на широком экране: у чужого правила своя телефонная
  // поправка, и высота первой строки записи ехала за шириной окна.
  const body = el("div", "frowb");
  body.append(node);
  row.append(dot, body);
  row.className += " " + leadKind(node);
  return row;
}

// Высоту первой строки записи задаёт не роль, а то, чем запись нарисована:
// пузырь, заголовок свёрнутого блока, строка инструмента или голая строка
// текста. Роль тут обманывает: размышление с текстом рисуется свёрнутым
// блоком, а без текста голой строкой, и кружок у второго уезжал вниз на
// высоту рамки с полями (замечание 1).
function leadKind(node) {
  const cls = " " + String((node && node.className) || "") + " ";
  if (cls.indexOf(" fold ") >= 0) return "f-fold";
  if (cls.indexOf(" trow2 ") >= 0) return "f-head";
  if (cls.indexOf(" msg ") >= 0 || cls.indexOf(" turn ") >= 0) return "f-bub";
  if (cls.indexOf(" tline ") >= 0) return "f-tline";
  return "f-line";
}

// Вызов, которым работа уходит агенту. Имя зависит от харнеса и от того, что
// именно делается: Agent и Task поднимают субагента, SendMessage продолжает уже
// поднятого. Работа уходит в обоих случаях, и метка у них одна: в ленте
// пользователя делегирование идёт как раз продолжениями, и серая точка на них
// рвала пару «ушло, вернулось» (замечание по снимку).
const delegTools = ["Agent", "Task", "SendMessage"];

function isDeleg(item) {
  // Отправка человеку в панель работы никому не передаёт: это реплика
  // разговора, и синей метки передачи у неё нет.
  if (item && item.human) return false;
  return Boolean(item && item.role === "tool" && delegTools.includes(item.tool));
}

// Исход записи цветом: пока ответа инструмента нет, ход считается идущим и
// кружок нейтрален, ошибка инструмента приходит признаком fail.
// Работа, отданная субагенту, и весть о том, что фоновый агент её закончил, это
// одно событие с двух концов, и метка у них общая, синяя: в ленте видно, куда
// работа ушла и когда вернулась (замечание 9). Начало узнаётся по имени
// инструмента, конец по машинной пометке записи, а не по словам заголовка.
function dotKind(item, out) {
  if (isDeleg(item)) return "deleg";
  // Реплика, доехавшая до работающего субагента, это та же передача работы:
  // служебная строка из бокового журнала носит ту же метку, что и вызов.
  if (item.role === "note" && (item.mark === "agent" || item.sub)) return "deleg";
  if (item.role !== "tool") return item.role === "toolout" && item.fail ? "bad" : "";
  if (!out && item.app && item.app.method === "item/completed") return item.fail ? "bad" : "ok";
  if (!out && String(item.key || "").startsWith("app:") && item.fail) return "bad";
  if (!out) return "";
  return out.fail ? "bad" : "ok";
}

function chatItem(item, project, sid) {
  // Пустой ответ инструмента в ленту не идёт: он есть только затем, чтобы
  // сервер видел закрытый вызов.
  if (item.role === "toolout" && !item.text) return el("span", "");
  if (item.role === "note") return replyEl(item);
  if ((item.role === "user" || item.role === "assistant") && (item.text || item.selection || item.proposal ||
    (item.shots || []).length || (item.frags || []).length || (item.materials || []).length || item.sel || item.pick)) {
    // Реплика, пришедшая каналом живых сессий, подписана источником: «с
    // дашборда» это реплика самого человека, он её и написал, а дашборд только
    // донёс. Обёртку канала сервер уже снял, тут остаётся чистый текст.
    // Автора называет сервер, когда он не тот, о ком говорит роль: каналом
    // живых сессий в ленту приходят слова другого агента, а роль у записи всё
    // равно user. «Вы» остаётся только у того, что человек написал сам, и
    // пузырь у чужих слов нейтральный, не пользовательский: подпись врала
    // заодно с цветом (замечание пользователя).
    const who = item.who || (item.role === "user" ? "вы" : "агент");
    // «из транскрипта» человеку не говорит ничего: он и так читает ленту
    // разговора. Остаётся время, а при нём источник, если он не обычный.
    const bits = [];
    if (item.time) bits.push(localTime(item.time));
    if (item.note) bits.push(item.note);
    if (item.sel) bits.push("с выделением");
    if (item.pick) bits.push("с местом экрана");
    if ((item.shots || []).length) bits.push("с картинкой");
    if ((item.frags || []).length) bits.push("с фрагментом");
    const wrap = chatBubble(who, selectionWords(item.text, item.selection), bits.join(", "), "", item.quote ? quoteEl(item) : null);
    wrap.dataset.messageKey = item.key || "";
    wrap.dataset.messageTime = item.time || "";
    if (item.sel) wrap.append(selFold(item.selFile || "постановка", item.sel));
    // Места экрана стоят при пузыре своим свёрнутым блоком: в самой реплике им
    // места нет, а терять описатель незачем, по нему находят место в коде.
    if (item.pick) wrap.append(pickFold(item.pickScreen || "", item.pick));
    for (const p of item.shots || []) {
      // Картинка лежит файлом на машине, и браузеру её отдаёт ручка вложений.
      const thumb = shotThumb(shotURL(p), baseName(p));
      thumb.addEventListener("error", () => {
        thumb.hidden = true;
        wrap.append(el("div", "svcline", "картинка не открылась: " + p));
      });
      wrap.append(thumb);
    }
    for (const p of item.frags || []) wrap.append(fragFold(p));
    for (const [index, material] of (item.materials || []).entries()) {
      const url = sessionURL(project, sid) + "/material/" + item.seq + "/" + index;
      wrap.append(chatMaterialNode(material, url));
    }
    return wrap;
  }
  return replyEl(item);
}

// Лента панели: последние реплики видны сразу, история подгружается сама от
// прокрутки вверх (DK-434). Разговор тут уже выбран (его адрес разбирает
// chatState), и сама лента приезжает общим куском (wireFeed): панели она
// достаётся с разделителями дней и своим поколением живых потоков, чтобы
// перерисованный рядом экран её не гасил.
// Адрес ленты для миниатюр вложений: chatItem рисуется без контекста, а ручка
// картинки живёт при чате, и её надо чем-то назвать.
let chatShotProject = "";
let chatShotSid = "";

// Адрес картинки собирается из её же пути: там стоит сессия-владелец, а лента
// бывает открыта другой (разговор продолжили резюмом, реплику принесло из
// чужой сессии). Взятая с открытой сессии, ручка отвечала 404, и в ленте
// оставался значок битого изображения (замечание тринадцатого круга POC).
// Вложенный снимок в ленте: миниатюра, которая по нажатию разворачивается во
// весь экран. Полноразмерная картинка прямо в ленте съедала бы её целиком, а
// маленькая без разворота нечитаема: на снимке человек показывает мелочь вроде
// сдвинутого кружка (замечание 5 четырнадцатого круга POC).
function shotThumb(src, name) {
  const thumb = el("img", "mshot");
  thumb.alt = "вложенный снимок";
  thumb.title = "Открыть снимок целиком";
  thumb.src = src;
  thumb.addEventListener("click", () => { shotOpen(src, name); });
  return thumb;
}

// Разворот снимка поверх страницы. Узел живёт при body, а не в ленте: лента
// прокручивается и режется своей коробкой, и картинка внутри неё разворачиваться
// некуда. Закрывается нажатием куда угодно и клавишей Esc.
let shotLens = null;

function shotOpen(src, name) {
  shotShut();
  const box = el("div", "shotbig");
  box.id = "shotbig";
  box.setAttribute("role", "dialog");
  box.setAttribute("aria-label", "снимок " + (name || "чата"));
  const pic = el("img");
  pic.alt = "снимок целиком";
  pic.src = src;
  box.append(pic);
  const shut = el("button", "shotx");
  shut.title = "Закрыть снимок";
  shut.setAttribute("aria-label", shut.title);
  shut.append(icon("close"));
  box.append(shut);
  box.addEventListener("click", () => { shotShut(); });
  shotLens = box;
  document.body.append(box);
  document.addEventListener("keydown", shotKey);
}

function shotKey(ev) {
  if (ev.key === "Escape") shotShut();
}

function shotShut() {
  const box = shotLens;
  shotLens = null;
  document.removeEventListener("keydown", shotKey);
  if (!box) return;
  if (box.parentElement && box.parentElement.removeChild) box.parentElement.removeChild(box);
  else if (document.body.removeChild) document.body.removeChild(box);
}

// Чтение фрагмента с сервера: полный текст лежит файлом в каталоге загрузок, и
// берётся ручкой вложений, как картинка миниатюрой. Владелец называется
// каталогом самого пути, как у адреса картинки: лента бывает открыта другим
// разговором, а вложение лежит у своего хозяина.
async function fetchClip(path) {
  const parts = String(path || "").split("/").filter(Boolean);
  const name = parts[parts.length - 1] || "";
  const owner = parts.length > 1 ? parts[parts.length - 2] : chatShotSid;
  const resp = await fetch(chatsURL(chatShotProject) + "/" + encodeURIComponent(owner) +
    "/clip?name=" + encodeURIComponent(name));
  if (!resp.ok) throw new Error("ответ " + resp.status);
  return resp.text();
}

// Разворот фрагмента поверх страницы: текст читают и копируют, а меняют его
// удалением и повторной вставкой. Узел живёт при body, как разворот снимка:
// лента прокручивается, и разворачиваться большой вставке в ней некуда.
let fragLens = null;

function fragOpen(text, name) {
  fragShut();
  const box = el("div", "shotbig fragbig");
  box.id = "shotbig";
  box.setAttribute("role", "dialog");
  box.setAttribute("aria-label", "фрагмент " + (name || "чата"));
  const pre = el("pre", "fragpre", text);
  box.append(pre);
  const copy = el("button", "shotx fragcp", "Копировать");
  copy.title = "Скопировать фрагмент целиком";
  copy.setAttribute("aria-label", copy.title);
  copy.addEventListener("click", (ev) => {
    ev.stopPropagation();
    copyInto(copy, text);
  });
  box.append(copy);
  const shut = el("button", "shotx");
  shut.title = "Закрыть фрагмент";
  shut.setAttribute("aria-label", shut.title);
  shut.append(icon("close"));
  box.append(shut);
  box.addEventListener("click", () => { fragShut(); });
  fragLens = box;
  document.body.append(box);
  document.addEventListener("keydown", fragKey);
}

function fragKey(ev) {
  if (ev.key === "Escape") fragShut();
}

function fragShut() {
  const box = fragLens;
  fragLens = null;
  document.removeEventListener("keydown", fragKey);
  if (!box) return;
  if (box.parentElement && box.parentElement.removeChild) box.parentElement.removeChild(box);
  else if (document.body.removeChild) document.body.removeChild(box);
}

function shotURL(path, project = chatShotProject) {
  const parts = String(path || "").split("/").filter(Boolean);
  const name = parts[parts.length - 1] || "";
  const owner = parts.length > 1 ? parts[parts.length - 2] : chatShotSid;
  return chatsURL(project) + "/" + encodeURIComponent(owner) +
    "/shot?name=" + encodeURIComponent(name);
}

function chatMaterialNode(material, url) {
  const row = el("div", "chat-material");
  const missing = () => row.replaceChildren(el("span", "svcline", "Материал недоступен: " + material.title));
  if (material.kind === "image") {
    const thumb = shotThumb(url, material.title);
    thumb.alt = material.title;
    thumb.addEventListener("error", missing);
    row.append(thumb);
  } else {
    const link = el("a", "", material.title);
    link.href = url;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    row.append(link);
    fetch(url, { method: "HEAD" }).then((response) => {
      if (!response.ok) missing();
    }).catch(missing);
  }
  return row;
}

function wireChatFeed(project, feed, sid, onItem, onFeed, keep, local, reading) {
  chatShotProject = project;
  chatShotSid = sid;
  chatFeedIn(project);
  return wireFeed(project, sid, {
    onItem,
    onFeed,
    keep,
    box: feed,
    scroll: feed,
    local,
    list: "mlist",
    tail: CHAT_TAIL,
    days: true,
    item: (item) => chatItem(item, project, sid),
    pair: toolPair,
    // Пустая лента остаётся пустой без приписки: пустой чат и так выглядит
    // пустым, а «в транскрипте нет ни одной реплики» читалось поломкой
    // (замечание пользователя).
    empty: "",
    live: chatLive,
    era: () => chatGen,
    ...reading,
  });
}

// Состояния своей реплики. Строка встаёт в ленту сразу, ещё до ответа
// сервера, и сама говорит, что с ней: на слабой связи молчание с надписью в
// углу экрана неотличимо от непрошедшей отправки, и человек жмёт «Отправить»
// второй раз. Нажимать на самой реплике нечего: неушедшее дожимает дашборд,
// как это делают телеграм с сигналом, а человеку остаётся смотреть.
const SENT_META = {
  queued: "в очереди",
  waiting: "ждёт витка",
  delivered: "доставлено агенту",
  read: "прочитано агентом",
  // Реплика разговора и реплика задачи ложатся строкой во вход, и списка
  // лежащего у этих ручек нет: обещать «доставлено» по ним нечем, а честное
  // состояние это лежащая строка, которую заберёт ближайший ход.
  lying: "лежит во входе чата",
};

// Доставка приходит без человека: подхват (hooks/chat-in.py) вносит лежащую
// строку прямо в идущий виток, и узнать об этом дашборд может только
// перечитыванием «Входящих». Шаг короткий, чтение дешёвое, а без него
// доставленная реплика выглядела бы ждущей до следующего открытия чата.
const OUTBOX_POLL = 15000;

// Детали доставки для подсказки подписи. Время у отметки есть всегда, а сессия
// не всегда: строку, съеденную вопросом витка (--ask), не называл никакой
// виток, и пустая скобка там была бы вопросом без ответа.
function deliveredMeta(mark) {
  if (!mark) return "";
  const at = mark.at ? localTime(mark.at) : "";
  return (at ? "в " + at : "") +
    (mark.session ? ", сессия " + String(mark.session).slice(0, 8) : "");
}

// Шаг повтора: первая задержка короткая, дальше удвоение до потолка, чтобы
// сутки без связи не превратились в тысячи запросов. Через OUTBOX_STUCK
// подпись реплики перестаёт молчать о причине и начинает считать время:
// молчаливое «в очереди» на пятой минуте неотличимо от отправленного.
const OUTBOX_FIRST = 2000;
const OUTBOX_MAX = 60000;
const OUTBOX_STUCK = 60000;

// Свои отправки помнит браузер (приём DK-246): отметок прочитанного у сервера
// нет, «Входящие» знают только лежащее, а подхваченная витком строка из них
// просто уходит. Дашборд держит список своих реплик сам и по пропаже строки
// из «Входящих» показывает её прочитанной; в другом браузере такого следа не
// будет, зато своего источника правды дашборд не заводит, состояние остаётся
// в файле цели.
const SENT_KEY = "devkit.chat.sent.";
const SENT_MAX = 50;

function sentRead(project, id) {
  try {
    const raw = JSON.parse(localStorage.getItem(SENT_KEY + project + "/" + id) || "[]");
    if (!Array.isArray(raw)) return [];
    return raw.filter((m) => m && m.text).map((m) => ({
      text: m.text,
      // Записи прошлой версии дашборда («отправляется...» и «не ушло»)
      // становятся очередью: их как раз и надо дожать, а не выбросить.
      state: SENT_META[m.state] ? m.state : "queued",
      at: m.at || "",
      line: m.line || "",
      since: m.since || Date.now(),
    }));
  } catch (err) {
    // Приватное окно запрещает хранилище, битую запись читать тоже нечем:
    // чат тогда живёт без памяти о прошлых отправках, но работает.
    return [];
  }
}

// Здесь же и живёт очередь исходящих: неушедшая реплика лежит в том же
// списке состоянием «в очереди», поэтому перезагрузка страницы её не теряет,
// а следующее открытие чата подхватывает и дожимает.
function sentWrite(project, id, list) {
  try {
    const keep = list.slice(-SENT_MAX).map((m) => ({
      text: m.text, state: m.state, at: m.at, line: m.line || "", since: m.since || 0,
    }));
    localStorage.setItem(SENT_KEY + project + "/" + id, JSON.stringify(keep));
  } catch (err) {
    return;
  }
}

// Ручка сообщения цели: реплика ложится в раздел «Входящие» файла цели, и
// адрес этот у очереди исходящих параметром, а не в её теле. Панель разговора
// (DK-435) поднимает ту же очередь над другой ручкой.
function goalMessageURL(project, id) {
  return "/api/projects/" + encodeURIComponent(project) +
    "/goals/" + encodeURIComponent(id) + "/message";
}

// Отправленное человеком под лентой чата: свои реплики со своими состояниями
// плюс чужие строки «Входящих» (их мог положить другой браузер или рука).
// Пустая коробка остаётся без слов, как и пустая лента: сбой чтения рисуется
// своим узлом div.error, и пустота от поломки остаётся отличима.
function makeOutbox(project, id, box, url, opts) {
  // Список лежащего есть только у ручки цели: «Входящие» читаются тем же
  // адресом, каким пишутся. У ручек разговора и задачи чтения нет вовсе, и
  // очередь тогда живёт без сверки: отправленная реплика подписана лежащей во
  // входе, а не выдуманным «доставлено».
  const readable = !(opts && opts.read === false);
  const mine = sentRead(project, id);
  let others = [];
  // Отметки доставки лежащих строк, ключ это строка «Входящих» целиком.
  let marks = new Map();
  let failed = "";
  // Заход очереди идёт по одному: два параллельных дожима слали бы один и тот
  // же текст дважды. told помнит, о какой реплике человеку уже сказали, чтобы
  // повторы не молотили флешем в углу.
  let timer = null;
  let wait = OUTBOX_FIRST;
  let pumping = false;
  let stopped = false;
  const told = new Set();

  // Долгая неудача не выглядит отправленной: после OUTBOX_STUCK подсказка
  // подписи называет причину и считает минуты, а до того «в очереди»
  // одинаково подходит и идущему запросу, и первым неудачным попыткам.
  const stateOf = (m) => {
    if (m.state === "delivered") {
      return { kind: "done", word: SENT_META.delivered, tip: deliveredMeta(m.mark) };
    }
    if (m.state === "read") return { kind: "read", word: SENT_META.read, tip: "" };
    if (m.state !== "queued") {
      return { kind: "wait", word: SENT_META[m.state] || SENT_META.queued, tip: "" };
    }
    const held = m.since ? Date.now() - m.since : 0;
    if (held < OUTBOX_STUCK) return { kind: "wait", word: SENT_META.queued, tip: "" };
    return {
      kind: "wait",
      word: SENT_META.queued,
      tip: "связи нет, " + Math.max(1, Math.round(held / 60000)) + " мин",
    };
  };

  const bubble = (m) => {
    const st = stateOf(m);
    const wrap = chatBubble("вы", m.text, m.at || "", st.tip, null, stateMark(st.kind, st.word));
    wrap.classList.add("m-" + m.state);
    if (m.state === "queued" && st.tip) wrap.classList.add("m-stuck");
    return wrap;
  };

  const draw = () => {
    box.replaceChildren();
    // Чужая строка тоже несёт своё состояние: положить её мог другой браузер
    // или рука, а доставка у неё та же самая.
    for (const line of others) {
      const mark = marks.get(line);
      box.append(chatBubble("вы", line, "", mark ? deliveredMeta(mark) : "",
        null, stateMark(mark ? "done" : "wait",
          mark ? SENT_META.delivered : SENT_META.waiting)));
    }
    for (const m of mine) box.append(bubble(m));
    if (failed) box.append(el("div", "error", failed));
  };

  // Сверка с «Входящими»: своя строка на месте и с отметкой значит
  // «доставлено агенту», на месте без отметки значит «ждёт витка», пропавшая
  // значит подхваченная, и след её остаётся в ленте прочитанным.
  const read = async () => {
    if (!readable) return;
    let r;
    try {
      r = await api(url);
    } catch (err) {
      // Обрыв связи и на чтении говорит словами: пустая коробка под лентой
      // неотличима от опустевших «Входящих».
      failed = "«Входящие» не прочитались: " + (err && err.message ? err.message : "связи нет");
      draw();
      return;
    }
    if (!r.ok) {
      failed = r.body.error || "«Входящие» не прочитались";
      draw();
      return;
    }
    failed = "";
    const pending = r.body.pending || [];
    marks = new Map((r.body.delivered || []).map((mark) => [mark.line, mark]));
    const known = new Set(mine.map((m) => m.line).filter(Boolean));
    others = pending.filter((line) => !known.has("- " + line));
    for (const m of mine) {
      if (m.state === "queued") continue;
      const line = String(m.line).replace(/^- /, "");
      if (!pending.includes(line)) {
        m.state = "read";
        m.mark = null;
        continue;
      }
      m.mark = marks.get(line) || null;
      m.state = m.mark ? "delivered" : "waiting";
    }
    sentWrite(project, id, mine);
    draw();
  };

  // Перечитывание идёт по кругу, пока чат открыт: доставку делает не человек,
  // и без своего отсчёта состояние реплики менялось бы только следующей
  // отправкой. Заход один: таймер заводится в конце чтения, а не рядом с ним.
  let poll = null;
  const load = async () => {
    try {
      await read();
    } finally {
      if (readable && !stopped && poll === null) {
        poll = pollOnce(OUTBOX_POLL, () => { poll = null; load().catch(console.error); });
      }
    }
  };

  // Неудача оставляет реплику в очереди: дожимать её будет pump, а человеку
  // говорится один раз, дальше за состояние отвечает сама реплика.
  const hold = (m, said) => {
    m.state = "queued";
    if (!told.has(m)) {
      told.add(m);
      sayResult(said, true);
    }
    sentWrite(project, id, mine);
    draw();
    return false;
  };

  const post = async (m) => {
    let r;
    try {
      r = await api(url, { method: "POST", body: { text: m.text } });
    } catch (err) {
      // Оборванная связь это не ответ со статусом: fetch бросает исключение, и
      // без перехвата реплика вылетела бы из очереди с необработанной ошибкой.
      // Ровно этот случай видно с телефона в авиарежиме.
      return hold(m, "сообщение в очереди: " + (err && err.message ? err.message : "связи нет"));
    }
    let said = r.body.message || r.body.error || "";
    if (r.ok && r.body.note) said += " (" + r.body.note + ")";
    if (!r.ok) return hold(m, said || "сообщение в очереди, отправлю снова");
    sayResult(said);
    m.line = r.body.line || "";
    m.state = readable ? "waiting" : "lying";
    // Повтор сервер кладёт в ту же строку «Входящих», и второй пузырь на неё
    // был бы тем же обманом, что и вторая строка в файле цели.
    const twin = mine.findIndex((o) => o !== m && o.line && o.line === m.line);
    if (twin >= 0) mine.splice(mine.indexOf(m), 1);
    sentWrite(project, id, mine);
    draw();
    await load();
    return true;
  };

  // Задержка перед следующим заходом очереди: растёт от неудачи к неудаче,
  // сбрасывается удачной отправкой и возвращением сети.
  const plan = () => {
    if (stopped || timer) return;
    timer = setTimeout(() => { timer = null; pump().catch(console.error); }, wait);
    wait = Math.min(wait * 2, OUTBOX_MAX);
  };

  // Очередь дожимается сама: пока в списке есть «в очереди», дашборд пробует
  // отправку снова, по растущей задержке, по событию online и при следующем
  // открытии чата. Дублей от этого не будет, и держится это свойство на
  // сервере: ручка message узнаёт свою неподхваченную строку во «Входящих» и
  // второй раз её не кладёт (pendingSame в messages.go, DK-281). Сломав там
  // узнавание, здесь получат по строке на каждый повтор.
  //
  // Флаг stopped проверяется после каждого ожидания, и это не перестраховка:
  // уход с экрана застаёт цикл на await, снятого таймера ему мало, и без
  // проверки он доживал бы до следующего plan(). Вернувшийся в тот же чат
  // человек поднял бы вторую очередь на ту же запись, и один текст слали бы
  // два цикла разом (замечание ревью DK-287).
  const pump = async () => {
    if (pumping || stopped) return;
    pumping = true;
    try {
      for (;;) {
        const m = mine.find((o) => o.state === "queued");
        if (!m || stopped) return;
        const sent = await post(m);
        if (stopped) return;
        if (!sent) {
          plan();
          return;
        }
        wait = OUTBOX_FIRST;
      }
    } finally {
      pumping = false;
    }
  };

  // Вернувшаяся сеть это повод не ждать отсчёта: телефон вышел из метро, и
  // сообщение уходит сразу.
  const wake = () => {
    if (stopped) return;
    wait = OUTBOX_FIRST;
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    pump().catch(console.error);
  };
  window.addEventListener("online", wake);

  const stop = () => {
    stopped = true;
    if (timer) clearTimeout(timer);
    timer = null;
    if (poll) poll();
    poll = null;
    window.removeEventListener("online", wake);
  };

  const send = async (text) => {
    const m = {
      text,
      state: "queued",
      at: localTime(new Date().toISOString()),
      line: "",
      since: Date.now(),
    };
    mine.push(m);
    if (mine.length > SENT_MAX) mine.splice(0, mine.length - SENT_MAX);
    // Запись до первой попытки: закрытая на полуслове вкладка не должна
    // унести текст с собой.
    sentWrite(project, id, mine);
    draw();
    await pump();
    return m.state !== "queued";
  };

  return { load, send, draw, pump, stop };
}

async function sendMessage(project, id, ta, out) {
  const text = ta.value.trim();
  if (!text) return;
  ta.value = "";
  sayResult("отправка сообщения для " + id + "...");
  await out.send(text);
}


// ---- Панель разговора (LLD DK-430, решения 5 и 6) ----
//
// Разговор открывается панелью справа поверх любого экрана проекта, и доска
// остаётся домом. Прежде разговор жил двумя экранами: «Живой статус» показывал
// ленту без поля ввода, «Чат с агентом» ту же ленту с полем, но заведён был
// одним целям, а с экрана задачи разговор не открывался вовсе. Теперь это один
// элемент: одна лента, одна очередь исходящих, одно поле ввода. Этап работы,
// журнал витка, кнопка стопа и признаки живости остались на экране задачи, где
// они и есть предмет, а полоса tmux убрана совсем.

// Ширина панели одна на весь дашборд, а не на задачу: человек ставит её под
// свой экран, а не под предмет разговора.
// Диапазон меряет ленту, а не панель целиком: колонки списка разговоров в
// панели больше нет, и --cw достаётся ленте без остатка. Пока колонка стояла
// призраком, те же 320..640 давали ленте 148..468, и панель почти не
// раздвигалась (замечание 3).
// Верхнего предела в точках у панели больше нет: разговор бывает главным
// делом экрана, а доска при нём справкой, и упор в 640 точек на широком
// мониторе мешал (замечание пользователя). Потолок теперь меряется самим
// окном: панель тянется почти во весь экран, оставляя доске узкую полосу.
// Нижний предел остался прежним: уже 320 точек лента нечитаема.
const CHAT_W_KEY = "devkit.chat.width";
const CHAT_W_MIN = 320;
const CHAT_W_DEF = 420;
// Полоса доски, которая остаётся видной при самой широкой панели: за неё
// берутся, чтобы вернуть панель назад, и съедать её целиком незачем.
const CHAT_W_KEEP = 72;

function chatMax() {
  const win = typeof window !== "undefined" && window.innerWidth ? window.innerWidth : 0;
  if (!win) return CHAT_W_MIN * 4;
  return Math.max(CHAT_W_MIN, win - CHAT_W_KEEP);
}

function chatClamp(w) {
  return Math.max(CHAT_W_MIN, Math.min(chatMax(), Math.round(w) || CHAT_W_DEF));
}

// Ширина уезжает в корень переменной, а не в стиль самой панели: медиазапросу
// узкого экрана переменную перебить нечем, а вот объявление ширины он меняет
// на свою, и панель занимает экран целиком без спора со стилем узла.
function putChatWidth(w) {
  const px = chatClamp(w);
  document.documentElement.style.setProperty("--cw", px + "px");
  // Панель отнимает ширину у доски рядом, и место таблицы становится другим:
  // колонки укладываются в него тут же, иначе строка вылезала бы за карточку
  // на всё время, пока панель открыта.
  tblWidthsAll();
  return px;
}

// Память ширины хранит запрошенное человеком, а обрезает его окно при чтении:
// панель, растянутая на широком мониторе, не должна усыхать навсегда от
// одного захода с ноутбука.
function chatWidth() {
  let saved = 0;
  try {
    saved = Number(localStorage.getItem(CHAT_W_KEY)) || 0;
  } catch (err) {
    // Приватное окно запрещает хранилище: панель тогда живёт шириной по
    // умолчанию, но работает.
    saved = 0;
  }
  return chatClamp(saved || CHAT_W_DEF);
}

function saveChatWidth(w) {
  try {
    localStorage.setItem(CHAT_W_KEY, String(Math.max(CHAT_W_MIN, Math.round(w) || CHAT_W_DEF)));
  } catch (err) {
    return;
  }
}

// Хват за левый край панели: тянут её к середине экрана, поэтому ширина это
// расстояние от правого края окна до пальца. Захват указателя нужен затем,
// чтобы быстрый жест не терял панель, уехав курсором на ленту.
// Хват ширины панели. Тянуть его можно только с зажатой кнопкой, и это
// проверяется на каждом движении, а не одним флагом: отпускание за пределами
// окна, над чужим фреймом или потеря захвата оставляли флаг поднятым, и панель
// потом сужалась от одного проведения курсора над полоской, без нажатия вовсе
// (замечание 7 четвёртого круга POC).
// Хват высоты поля ввода: тянут за полосу над полем, поле растёт вверх. Мера
// та же, что у хвата ширины панели: тяга проверяется по зажатой кнопке на
// каждом движении, а не одним флагом, иначе потерянное отпускание оставляет
// поле тянущимся за курсором.
const TA_MIN = 44;
const TA_MAX = 420;

function wireTaGrip(grip, ta, done, cap) {
  let from = 0;
  let base = 0;
  let held = false;
  const height = () => {
    const box = ta.getBoundingClientRect ? ta.getBoundingClientRect() : null;
    return box && box.height ? box.height : ta.offsetHeight || TA_MIN;
  };
  const set = (h) => {
    ta.style.height = Math.max(TA_MIN, Math.min(cap ? cap() : TA_MAX, Math.round(h))) + "px";
  };
  grip.addEventListener("pointerdown", (ev) => {
    if (ev.button !== undefined && ev.button !== 0) return;
    held = true;
    from = ev.clientY;
    base = height();
    if (grip.setPointerCapture) grip.setPointerCapture(ev.pointerId);
    if (ev.preventDefault) ev.preventDefault();
  });
  grip.addEventListener("pointermove", (ev) => {
    if (!held) return;
    if (ev.buttons === 0) {
      held = false;
      return;
    }
    // Тянут вверх, поле растёт: разница берётся с обратным знаком, потому что
    // ось экрана считает вниз.
    set(base + (from - ev.clientY));
  });
  const release = () => {
    if (held && done) done(height());
    held = false;
  };
  grip.addEventListener("pointerup", release);
  grip.addEventListener("pointercancel", release);
  grip.addEventListener("lostpointercapture", release);
  window.addEventListener("pointerup", release);
}

function chatInputSize(wrap, ta, manual) {
  const limit = () => {
    const view = window.visualViewport;
    const vh = view && view.height || window.innerHeight || TA_MAX * 2;
    const r = wrap.getBoundingClientRect();
    const top = view && view.offsetTop || 0;
    const visible = r.height > 0 ? Math.min(r.bottom, top + vh) - Math.max(r.top, top) : vh;
    return Math.max(TA_MIN, Math.min(TA_MAX, Math.floor(visible / 2)));
  };
  const resize = () => {
    const panel = wrap.closest && wrap.closest(".cpanel");
    const view = window.visualViewport;
    if (panel && view) {
      panel.style.maxHeight = Math.max(TA_MIN, view.height + view.offsetTop - panel.getBoundingClientRect().top) + "px";
    }
    const cap = limit();
    ta.style.height = "auto";
    const border = Math.max(0, (ta.offsetHeight || 0) - (ta.clientHeight || 0));
    ta.style.height = Math.min(cap, Math.max(TA_MIN, manual || 0, (ta.scrollHeight || 0) + border)) + "px";
    ta.style.overflowY = ta.scrollHeight > cap ? "auto" : "hidden";
  };
  return {
    resize, limit,
    minimum(h) { manual = h; resize(); },
    arm() {
      resize();
      const view = window.visualViewport;
      window.addEventListener("resize", resize);
      if (view) {
        view.addEventListener("resize", resize);
        view.addEventListener("scroll", resize);
      }
      const observer = typeof ResizeObserver === "function" ? new ResizeObserver(resize) : null;
      if (observer) observer.observe(wrap);
      chatLive.push(() => {
        window.removeEventListener("resize", resize);
        if (view) {
          view.removeEventListener("resize", resize);
          view.removeEventListener("scroll", resize);
        }
        if (observer) observer.disconnect();
      });
      if (typeof requestAnimationFrame === "function") requestAnimationFrame(resize);
    },
  };
}

function wireChatGrab(grab) {
  let held = 0;
  const width = (ev) => putChatWidth(window.innerWidth - ev.clientX);
  const release = (ev) => {
    if (!held) return;
    held = 0;
    saveChatWidth(ev && ev.clientX !== undefined ? width(ev) : chatWidth());
  };
  grab.addEventListener("pointerdown", (ev) => {
    // Тянут левой кнопкой: правая открывает меню, и хват под ней остался бы
    // зажатым после того, как меню закрыли.
    if (ev.button !== undefined && ev.button !== 0) return;
    held = ev.pointerId === undefined ? 1 : ev.pointerId + 1;
    if (grab.setPointerCapture) grab.setPointerCapture(ev.pointerId);
    if (ev.preventDefault) ev.preventDefault();
  });
  grab.addEventListener("pointermove", (ev) => {
    if (!held) return;
    // Кнопка отпущена мимо нас: движение с пустым buttons это уже не тяга, и
    // держаться за флаг тут нельзя. Ровно так терялось отпускание за краем
    // окна.
    if (ev.buttons === 0) {
      release(ev);
      return;
    }
    width(ev);
  });
  grab.addEventListener("pointerup", release);
  grab.addEventListener("pointercancel", release);
  // Захват теряется и без отпускания: другое окно перехватило указатель,
  // система показала жест. Без этого слушателя тяга оставалась бы включённой.
  grab.addEventListener("lostpointercapture", release);
  // Отпускание за пределами полоски ловится окном: захват его обычно приносит
  // сам, но на потерянном захвате остаётся только это.
  window.addEventListener("pointerup", release);
  window.addEventListener("blur", () => release(null));
}

// Ширина колонки меню слева. Хват стоит на её правом крае, мера это расстояние
// от левого края окна до пальца. Пределы свои: снизу колонка уже нечитаема,
// сверху её потолок и полоса доски рядом считаются одним числом (замечание
// пользователя: на 208 точках в колонку ничего не влезало и раздвинуть её
// было нечем).
const SIDE_W_KEY = "devkit.side.width";
const SIDE_W_MIN = 176;
const SIDE_W_DEF = 208;
const SIDE_W_MAX = 480;
// Полоса доски, которая остаётся видной рядом с самой широкой колонкой: за
// неё берутся, чтобы вернуть колонку назад.
const SIDE_W_KEEP = 560;

function sideMax() {
  const win = typeof window !== "undefined" && window.innerWidth ? window.innerWidth : 0;
  if (!win) return SIDE_W_MAX;
  return Math.max(SIDE_W_MIN, Math.min(SIDE_W_MAX, win - SIDE_W_KEEP));
}

function sideClamp(w) {
  return Math.max(SIDE_W_MIN, Math.min(sideMax(), Math.round(w) || SIDE_W_DEF));
}

// Ширина уезжает в корень переменной той же дорогой, что и у панели разговора:
// объявление ширины узла меняет только свой автор, а переменную меняет хват.
function putSideWidth(w) {
  const px = sideClamp(w);
  document.documentElement.style.setProperty("--sw", px + "px");
  // Колонка отнимает ширину у доски рядом, и колонки таблиц ложатся заново.
  tblWidthsAll();
  return px;
}

// Память ширины хранит запрошенное человеком, а читается она через пределы:
// колонка, растянутая на широком мониторе, не должна усыхать навсегда от
// одного захода с ноутбука.
function sideWidth() {
  let saved = 0;
  try {
    saved = Number(localStorage.getItem(SIDE_W_KEY)) || 0;
  } catch (err) {
    // Приватное окно запрещает хранилище: колонка тогда живёт шириной по
    // умолчанию, но тянется.
    saved = 0;
  }
  return sideClamp(saved || SIDE_W_DEF);
}

function saveSideWidth(w) {
  try {
    localStorage.setItem(SIDE_W_KEY, String(Math.max(SIDE_W_MIN, Math.round(w) || SIDE_W_DEF)));
  } catch (err) {
    return;
  }
}

// Хват колонки. Правила тяги те же, что у панели разговора: зажатая кнопка
// проверяется на каждом движении, а не одним флагом, и потеря захвата, и
// размытие окна гасят тягу сразу.
function wireSideGrab(grab) {
  if (!grab) return;
  let held = 0;
  const width = (ev) => putSideWidth(ev.clientX);
  const release = (ev) => {
    if (!held) return;
    held = 0;
    saveSideWidth(ev && ev.clientX !== undefined ? width(ev) : sideWidth());
  };
  grab.addEventListener("pointerdown", (ev) => {
    // Тянут левой кнопкой: правая открывает меню, и хват под ней остался бы
    // зажатым после того, как меню закрыли.
    if (ev.button !== undefined && ev.button !== 0) return;
    held = ev.pointerId === undefined ? 1 : ev.pointerId + 1;
    if (grab.setPointerCapture) grab.setPointerCapture(ev.pointerId);
    if (ev.preventDefault) ev.preventDefault();
  });
  grab.addEventListener("pointermove", (ev) => {
    if (!held) return;
    if (ev.buttons === 0) {
      release(ev);
      return;
    }
    width(ev);
  });
  grab.addEventListener("pointerup", release);
  grab.addEventListener("pointercancel", release);
  grab.addEventListener("lostpointercapture", release);
  window.addEventListener("pointerup", release);
  window.addEventListener("blur", () => release(null));
}

// Экран под панелью: адрес без хвоста разговора. Старые адреса ложатся сюда же,
// поэтому «закрыть» с них ведёт на доску или на экран задачи, а не в пустоту.
// Последний открытый разговор помнится между заходами: человек возвращается в
// дашборд к тому же диалогу, а не к пустой панели (замечание 19).
const CHAT_LAST_KEY = "devkit.chat.last";

// Набранная, но не отправленная реплика живёт в localStorage по ключу диалога:
// текст бывает длинным и обдуманным, а перезагрузка страницы уносила его
// целиком (замечание 4 седьмого круга POC). Пишется он с задержкой, чтобы не
// дёргать хранилище на каждую букву, и стирается удачной отправкой.
const CHAT_DRAFT_KEY = "devkit.chat.draft.";

// Последний открытый чат задачи. Чатов у задачи бывает несколько, и открывать
// каждый раз первый из списка значит терять тот, в котором человек только что
// разговаривал (замечание 1 десятого круга POC). Ключ по задаче, а не общий:
// у соседней задачи свой последний чат.
const CHAT_TASK_KEY = "devkit.chat.task.";

function chatTaskLast(task) {
  try {
    return localStorage.getItem(CHAT_TASK_KEY + task) || "";
  } catch (err) {
    return "";
  }
}

function chatTaskLastSet(task, sid) {
  try {
    if (task && sid) localStorage.setItem(CHAT_TASK_KEY + task, sid);
  } catch (err) {
    // приватный режим браузера: память живёт до перезагрузки
  }
}

// Вложения реплики живут списком в памяти страницы, а не в localStorage:
// снимок это dataURL в мегабайты, и хранилище на нём отказывает по квоте,
// унося заодно текст черновика. Ссылки на вложения (вид, имя, путь файла) в
// хранилище едут: они крошечные, и по ним начатый разговор возвращает
// вложения после перезагрузки, а данные читаются ручками сервера. У
// незачатого разговора ссылки держит сама запись на сервере. Переключение
// разговора память не трогает, и вложения возвращаются вместе с недописанной
// репликой (замечание 6).
const chatClips = new Map();

function chatClipsRead(addr) {
  return chatClips.get(addr) || null;
}

function chatClipsWrite(addr, list) {
  if (list && list.length) chatClips.set(addr, list);
  else chatClips.delete(addr);
}

// Ссылка без данных: то, что идёт в хранилище и в запись незачатого разговора.
function clipLean(c) {
  return { kind: c.kind || "", name: c.name || "", path: c.path || "", bytes: c.bytes || 0 };
}

function chatClipsStoredRead(addr) {
  try {
    const raw = localStorage.getItem(CHAT_DRAFT_KEY + addr + ".clips");
    if (!raw) return null;
    const list = JSON.parse(raw);
    return Array.isArray(list) ? list : null;
  } catch (err) {
    return null;
  }
}

function chatClipsStoredWrite(addr, list) {
  try {
    if (list && list.length) {
      localStorage.setItem(CHAT_DRAFT_KEY + addr + ".clips", JSON.stringify(list.map(clipLean)));
    } else {
      localStorage.removeItem(CHAT_DRAFT_KEY + addr + ".clips");
    }
  } catch (err) {
    // приватный режим браузера: ссылки живут до перезагрузки
  }
}

// Порог свёртки вставки во фрагмент. Тот же порог, что у выжимки вывода
// команд (thresholdRunes в internal/frame/frame.go): чат и вывод команд не
// должны расходиться в том, что считать большим. Считается символами, а не
// байтами: кириллица в UTF-8 тяжелее втрое, и байтовый порог резал бы её
// раньше латиницы.
const CHAT_FOLD_RUNES = 4096;

function runesOf(text) {
  return Array.from(String(text || "")).length;
}

function chatDraftRead(addr) {
  try {
    return localStorage.getItem(CHAT_DRAFT_KEY + addr) || "";
  } catch (err) {
    return "";
  }
}

// Высота поля ввода это спутник черновика, а не вечная настройка дашборда:
// пока набранное лежит, поле остаётся тем же, каким его растянули, а отправка
// уносит и текст, и высоту (замечание пользователя про сброс после отправки).
function chatDraftHeight(addr) {
  try {
    return Number(localStorage.getItem(CHAT_DRAFT_KEY + addr + ".h")) || 0;
  } catch (err) {
    return 0;
  }
}

function chatDraftHeightWrite(addr, h) {
  try {
    if (h > 0) localStorage.setItem(CHAT_DRAFT_KEY + addr + ".h", String(Math.round(h)));
    else localStorage.removeItem(CHAT_DRAFT_KEY + addr + ".h");
  } catch (err) {
    // приватный режим браузера: высота живёт до перезагрузки
  }
}

function chatDraftWrite(addr, text) {
  try {
    if (text) localStorage.setItem(CHAT_DRAFT_KEY + addr, text);
    else localStorage.removeItem(CHAT_DRAFT_KEY + addr);
  } catch (err) {
    // приватный режим браузера: черновик живёт до перезагрузки
  }
}

// Задержка записи черновика: набор идёт быстрее, чем стоит трогать диск.
const CHAT_DRAFT_WAIT = 400;

// Черновик остаётся у видимого поля до готовности нового слота. При
// пришивании у того же объекта меняется адрес записи, поэтому поздний ввод
// и ответ на загрузку вложения сразу попадают в родившийся разговор.
const chatDraftOwners = new Map();
let chatDraftView = null;

function chatDraftKey(project, addr) {
  if (project && (addr === CHAT_BOARD || chatIsTask(addr) || chatIsNew(addr))) {
    return project + "/" + addr;
  }
  return addr;
}

function chatDraftLegacy(draft) {
  if (draft.key === draft.addr || draft.text || draft.height || draft.clips.length) return null;
  const text = chatDraftRead(draft.addr);
  const height = chatDraftHeight(draft.addr);
  const clips = chatClipsStoredRead(draft.addr) || [];
  return text || height || clips.length ? { text, height, clips } : null;
}

function chatDraftOwner(st) {
  const key = chatDraftKey(st.project, st.addr);
  let draft = chatDraftOwners.get(key);
  if (!draft) {
    const entry = st.blank && st.entry;
    draft = {
      addr: st.addr, key, blank: st.blank,
      text: chatDraftRead(key) || (entry && entry.draft) || "",
      height: chatDraftHeight(key),
      clips: chatClipsRead(key) || chatClipsStoredRead(key) || (entry && entry.files) || [],
      revision: 0, heightRevision: 0,
    };
    chatDraftOwners.set(key, draft);
  }
  return draft;
}

function chatDraftStore(draft) {
  if (draft.discarded) return;
  chatDraftWrite(draft.key, draft.text);
  chatDraftHeightWrite(draft.key, draft.height);
  chatClipsWrite(draft.key, draft.clips);
  chatClipsStoredWrite(draft.key, draft.clips);
}

// Вытесненный слот восстанавливает черновик из хранилища. Пока идёт
// запись вложения или запуск, ответ ещё может изменить тот же черновик.
// При недоступном хранилище или неудачной загрузке данные остаются в памяти.
function chatDraftEvict(key) {
  const draft = chatDraftOwners.get(key);
  if (!draft) return;
  draft.parked = true;
  if (draft.work || chatDraftRead(key) !== draft.text ||
      chatDraftHeight(key) !== Math.max(0, Math.round(draft.height))) return;
  const files = chatClipsStoredRead(key) || [];
  if (files.length !== draft.clips.length || draft.clips.some((clip, i) =>
    !clip.path || clip.path !== files[i].path || clip.kind !== files[i].kind)) return;
  chatDraftOwners.delete(key);
  chatClipsWrite(key, []);
}

function chatDraftWorkDone(draft) {
  draft.work -= 1;
  if (draft.parked && chatDraftOwners.get(draft.key) === draft) chatDraftEvict(draft.key);
}

function chatDraftDiscard(key) {
  const draft = chatDraftOwners.get(key);
  if (draft) {
    draft.discarded = true;
    draft.text = "";
    draft.clips = [];
  }
  chatDraftOwners.delete(key);
  chatDraftStore({ key, text: "", height: 0, clips: [] });
}

function chatLastSet(addr) {
  try {
    if (addr) localStorage.setItem(CHAT_LAST_KEY, addr);
    else localStorage.removeItem(CHAT_LAST_KEY);
  } catch (err) {
    // приватный режим браузера: память живёт до перезагрузки
  }
}

function chatLast() {
  try {
    return localStorage.getItem(CHAT_LAST_KEY) || "";
  } catch (err) {
    return "";
  }
}

// Переход по дашборду при открытой панели: хвост разговора приклеивается к
// новому адресу, и панель переживает переход, вместо того чтобы закрываться на
// каждом нажатии раздела (замечания 18 и 19). Панель это хвост, экран под ней
// меняется сам по себе, и рвать разговор ради смены экрана незачем.
// Замена адреса без новой записи в истории: так переезжают старые адреса на
// новые места. Хвост разговора едет с ними, панель это хвост.
function goSame(hash) {
  const chat = chatKeepTail(hash);
  const to = "#" + (chat ? hash + "/chat/" + chat : hash);
  if (location.hash !== to) history.replaceState(history.state || {}, "", to);
}

function goKeepingChat(hash) {
  const chat = chatKeepTail(hash);
  location.hash = chat ? hash + "/chat/" + chat : hash;
}

// Хвост разговора, уезжающий на новый адрес. Часть адресов панели ничего не
// значит сама по себе и читается «в том проекте, что сейчас на доске»: новый
// чат, чат задачи и общий чат доски. Смена проекта в шапке перечитывала такой
// хвост заново, и открытый разговор devkit сменялся пустым чатом соседней
// доски прямо под рукой (жалоба пользователя про «переключается на новый
// пустой диалог»). Тут хвост закрепляется за своим проектом ровно в тот
// момент, когда доска под панелью меняется: дальше адрес несёт проект собой и
// переезда не замечает, как давно не замечает его адрес из ленты.
function chatKeepTail(to) {
  const chat = route().chat;
  if (!chat) return "";
  const here = route().proj;
  const there = routeScreen(String(to || "").replace(/^#/, "")).proj;
  if (!here || !there || here === there) return chat;
  // Проект уже назван в самом адресе: перечитывать его не по чему.
  if (chat.includes(CHAT_PROJ_SEP)) return chat;
  // Адрес сессии значит один и тот же разговор с любой доски, и короткий хвост
  // ему дороже: закреплять там нечего.
  if (!chatIsNew(chat) && !chatIsTask(chat) && chat !== CHAT_BOARD) return chat;
  return here + CHAT_PROJ_SEP + chat;
}

function chatBase() {
  const h = decodeURIComponent(location.hash.replace(/^#/, ""));
  const cut = h.indexOf("/chat/");
  const rest = cut >= 0 ? h.slice(0, cut) : h;
  const old = rest.match(/^([^/]+)\/(agent|session)\/(.+)$/);
  if (old) return old[1] + (old[2] === "agent" ? "/" + old[3] : "");
  return rest;
}

// Сколько раз панель открывали в этой вкладке: по счётчику видно, есть ли куда
// возвращаться. Крестик тогда работает той же кнопкой «назад», и доска встаёт
// на прежнее место, а не перерисовывается сверху.
let chatDepth = 0;

// Адрес, которым панель толкнула историю в последний раз. Одного счётчика мало:
// адрес с тех пор мог смениться помимо панели (ссылка из ленты, набранный
// хвост, возврат кнопкой браузера), и «назад» уводил тогда не на экран под
// панелью, а на прежний чужой. Крестик работает кнопкой «назад» только на том
// самом адресе, который панель и толкнула.
let chatPushed = "";

function hashText() {
  return decodeURIComponent(String(location.hash || "").replace(/^#/, ""));
}

// Адрес разговора над экраном задачи и над доской: панель это хвост, и то, что
// под ней, открытие не трогает.
function taskChatHash(project, id) {
  return project + "/" + id + "/chat/" + id;
}

function boardChatHash(project, addr) {
  return project + "/chat/" + addr;
}

// Адрес чата с явным проектом. Раздел «Агенты» показывает работы всех досок
// разом, и своего проекта у него нет вовсе: панель, открытая оттуда, иначе
// взяла бы первый попавшийся и открыла чужой чат. Проект едет в самом адресе
// через «~», потому что хвост /chat/ это одна строка (замечание 3 восьмого
// круга POC). На экране проекта хвост остаётся коротким, как был.
const CHAT_PROJ_SEP = "~";

function chatAddr(project, addr) {
  return route().proj ? addr : project + CHAT_PROJ_SEP + addr;
}

// Разбор адреса обратно: проект и сам адрес чата.
function chatAddrParts(project, addr) {
  const cut = String(addr || "").indexOf(CHAT_PROJ_SEP);
  if (cut < 0) return { project, addr };
  return { project: addr.slice(0, cut), addr: addr.slice(cut + 1) };
}

// Адрес общего чата доски: привязки у него нет вовсе, и слово это не ID ни
// задачи, ни сессии (решение 7 LLD DK-430). Панель по нему открывает свежий
// разговор проекта без задачи, а список слева показывает остальные такие же.
const CHAT_BOARD = "board";

function chatIsBoard(addr) {
  return addr === CHAT_BOARD;
}

function openChat(addr) {
  const to = "#" + chatBase() + "/chat/" + addr;
  chatLastSet(addr);
  if (location.hash === to) return;
  history.pushState({ chat: addr }, "", to);
  chatDepth += 1;
  chatPushed = to.replace(/^#/, "");
  // Полоска возврата уходит с экрана сразу, а не ответом сети: разговор уже
  // открывается, и звать обратно в него больше некуда.
  paintChatBack();
  refresh().catch(console.error);
}

// Переключение разговора списком: адрес заменяется, а не толкается в историю.
// Пять просмотренных разговоров иначе стоили бы пяти нажатий «назад» до доски,
// а экран под панелью от переключения не меняется вовсе.
// Двинулся ли один хвост разговора: экран тот же и запрос тот же, значит под
// панелью перерисовывать нечего. Набор буквы в поиске экран не меняет (запрос в
// ключ не входит нарочно), но выдачу обновить обязан, поэтому запрос
// сравнивается отдельно.
function chatOnlyMove(rt) {
  return Boolean(shownScreen) && screenKey(rt) === shownScreen && (rt.q || "") === shownQuery;
}

// Панель это хвост адреса, и её движение экрана под ней не касается. Полный
// обход (список проектов, подписки, доска, пересборка списка строк) на каждое
// переключение чата стоил человеку задержки на ровном месте: до правки первый
// отклик приходил через ответ сети, а не сразу (замер poc_bench_chat).
function repaintChatOnly(created) {
  paintChat(shownProject, route().chat, shownBoard, shownWorks, created).catch(console.error);
}

function switchChat(addr, created) {
  const to = "#" + chatBase() + "/chat/" + addr;
  chatLastSet(addr);
  if (location.hash === to) return;
  history.replaceState({ chat: addr }, "", to);
  // Замена стоит на той же записи истории: если её толкнула панель, то «назад»
  // с переключённого разговора по-прежнему ведёт на экран под ним.
  if (chatPushed) chatPushed = to.replace(/^#/, "");
  repaintChatOnly(created);
}

// Переход по ссылке из разговора. На широком экране панель стоит сбоку, экран
// под ней меняется сам, и рвать разговор незачем. На телефоне панель занимает
// экран целиком, и показать переход было негде: человек нажимал на ID задачи
// в реплике и оставался в той же ленте, а ссылка выглядела мёртвой (замечание
// пользователя). Тут панель отдаёт экран цели: хвост разговора уходит из
// адреса, сам разговор остаётся в памяти, и полоска возврата приводит в него
// обратно одним касанием. Кнопка «назад» браузера ведёт туда же: адрес с
// хвостом остался прежней записью истории.
function goFromChat(addr) {
  const chat = route().chat;
  if (!chat || !narrowScreen()) {
    goKeepingChat(addr);
    return;
  }
  chatLastSet(chat);
  shutChatPanel();
  location.hash = addr;
  paintChatBack();
}

// Полоска возврата в разговор: стоит на телефоне, когда экран отдан доске, а
// разговор ещё помнится: панель закрыта крестиком или ушла с переходом по
// ссылке из реплики. На широком экране панель никуда не девалась, и
// возвращаться неоткуда. Полоску снимает пустая память: протухший адрес
// стирается сам при пробе ленты.
// tailGone говорит, что хвост разговора уходит из адреса этим же ходом:
// история ещё не отработала назад, а полоска обязана встать сразу, не ответом
// сети.
function paintChatBack(tailGone) {
  const back = document.getElementById("cback");
  if (!back) return;
  const last = chatLast();
  const chat = tailGone ? "" : route().chat;
  const show = Boolean(last) && !chat && narrowScreen();
  back.hidden = !show;
  if (!show) {
    back.dataset.addr = "";
    back.replaceChildren();
    return;
  }
  if (back.dataset.addr === last && back.children.length) return;
  back.dataset.addr = last;
  const btn = barBtn("btn cbackbtn", "Вернуться в разговор", "i-chat");
  btn.addEventListener("click", () => { openChat(last); });
  back.replaceChildren(btn);
}

function closeChat() {
  // На телефоне крестик память разговора держит: панель отдала экран доске, а
  // вернуться в разговор хочется одним касанием, и дорогу назад показывают
  // полоска внизу и кнопка чата в шапке (DK-1546). На широком экране панель
  // стоит сбоку, и закрытие значит «разговор окончен»: память снимается, и
  // вернувшись, человек видит дашборд, а не разговор, от которого он ушёл
  // нарочно.
  chatLastSet(narrowScreen() ? route().chat : "");
  // Панель уходит с экрана сразу, до всякой истории и сети: экран под ней уже
  // нарисован, ждать от закрытия нечего вовсе.
  shutChatPanel();
  // Полоска возврата встаёт тем же ходом: адрес ещё держит хвост, пока
  // история идёт назад, а панель уже закрыта.
  paintChatBack(true);
  if (chatDepth > 0 && hashText() === chatPushed) {
    chatDepth -= 1;
    chatPushed = "";
    history.back();
    return;
  }
  // Пришли по ссылке снаружи: возвращаться некуда, и панель закрывается
  // заменой адреса на тот экран, что под ней.
  history.pushState({}, "", "#" + chatBase());
}

// Пул панелей разговоров. Переключение чата пересобирало панель заново, и
// возврат в уже открытый разговор стоил похода в сеть за состоянием: человек
// смотрел на «чат открывается...» там, где всё уже было нарисовано. Открытая
// панель теперь не сносится, а прячется, и возврат показывает готовый узел.
//
// Прячется слот через content-visibility, а не display:none: браузер держит
// отрисовку скрытого поддерева, и повторный показ не платит за раскладку.
// Бонусом при узле остаются позиция прокрутки и раскрытые блоки.
//
// Свежесть спрятанного никто не сторожит: опроса по спрятанным чатам нет
// вовсе, живые потоки уходящего разговора гасит closeChatLive, а дельта
// доезжает обычным путём, уже после мгновенного показа.
const CHAT_POOL_MAX = 6;

// Ключ разговора -> узел слота. Порядок вставки это и есть свежесть: ключ
// показанного переставляется в конец, вытесняется давний.
const chatPool = new Map();

// chatSlotKeys перечисляет разговоры пула от давнего к свежему. Снаружи по
// нему видно, что именно лежит готовым и что вытеснено.
function chatSlotKeys() {
  return Array.from(chatPool.keys());
}

function chatSlotFace(node, on) {
  node.className = "cslot" + (on ? "" : " off");
  node.setAttribute("aria-hidden", on ? "false" : "true");
}

// chatSlotShow показывает слот ключа и прячет остальные. Пустой ключ прячет
// все: так уходит закрытая панель, не теряя готовых узлов.
function chatSlotShow(key) {
  for (const [k, node] of chatPool) {
    if (node.moved && k !== key) {
      chatPool.delete(k);
      node.remove();
    } else chatSlotFace(node, k === key);
  }
}

// chatSlotPut кладёт свежесобранный разговор в слот и показывает его. Слот с
// тем же ключом переиспользуется: узел стоит на месте, меняется его начинка.
function chatSlotPut(pin, key, kids) {
  let node = chatPool.get(key);
  if (!node) {
    node = el("div", "cslot");
    pin.append(node);
  }
  node.replaceChildren(...kids);
  node.moved = false;
  chatPool.delete(key);
  chatPool.set(key, node);
  // Вытеснение по давности: узел сносится совсем, и такой чат вернётся
  // обычным путём, сборкой заново.
  while (chatPool.size > CHAT_POOL_MAX) {
    const old = chatPool.keys().next().value;
    const dead = chatPool.get(old);
    chatPool.delete(old);
    if (dead && dead.remove) dead.remove();
    const st = dead?.st;
    if (!st) continue;
    const draftKey = chatDraftKey(st.project, st.addr);
    if (!Array.from(chatPool.values()).some(slot =>
      slot.st && chatDraftKey(slot.st.project, slot.st.addr) === draftKey)) chatDraftEvict(draftKey);
  }
  // Плашки ожидания в контейнере панели живут до готового разговора: с приходом
  // слота им там делать нечего.
  for (const kid of Array.from(pin.children || [])) {
    if (kid !== node && !String(kid.className || "").includes("cslot")) {
      if (kid.remove) kid.remove();
    }
  }
  chatSlotShow(key);
  return node;
}

// Снятие панели по месту: узел прячется, живые потоки разговора закрываются, а
// экран под панелью остаётся как был.
function shutChatPanel() {
  const panel = document.getElementById("cpanel");
  const pin = document.getElementById("cpin");
  if (!panel || !pin) return;
  closeChatLive();
  chatDropShut();
  chatOpen = "";
  chatFill = null;
  chatShown = { project: "", sid: "", task: "" };
  // Готовые узлы остаются в пуле: закрытую панель открывают тем же разговором,
  // и сносить его ради закрытия значит платить за возврат второй раз.
  chatSlotShow("");
  for (const kid of Array.from(pin.children || [])) {
    if (!String(kid.className || "").includes("cslot") && kid.remove) kid.remove();
  }
  panel.hidden = true;
}

// Адрес разговора это либо id сессии, либо ID задачи, и второе значит
// «последний разговор этой задачи». Форма ID проверяется тут же: у сессии он
// длиннее и с дефисами внутри шестнадцатеричных кусков.
const CHAT_TASK_RE = /^[A-Za-zА-Яа-я]{2,8}-\d+$/;

function chatIsTask(addr) {
  return CHAT_TASK_RE.test(addr || "");
}

function sessionMessageURL(project, sid) {
  return sessionURL(project, sid) + "/message";
}

// ---- Панель разговора, переделка POC (ветка poc-chat) ----
//
// Диалог это сессия харнеса, один к одному с транскриптом. Список диалогов
// стоит выпадающим списком с поиском в шапке окна, отдельной колонки под него
// нет. Реплика едет прямо в процесс: живому агенту через tmux send-keys,
// кончившемуся резюмом той же сессии, новому диалогу первым аргументом
// клиента. Отложенной доставки и очереди исходящих тут больше нет вовсе.

// Адрес пустого диалога: он заведён кнопкой «+», сессии у него ещё нет, и
// поднимет её первая реплика человека. Задача едет хвостом через двоеточие
// («new:DK-397»): заведённый с экрана задачи диалог поднимается в её дереве и
// с её же фильтром списка, а без хвоста это разговор ни о чём конкретном.
const CHAT_NEW = "new";

function chatIsNew(addr) {
  return addr === CHAT_NEW || String(addr || "").startsWith(CHAT_NEW + ":");
}

function chatNewTask(addr) {
  const tail = String(addr || "").slice(CHAT_NEW.length + 1);
  return chatIsTask(tail) ? tail : "";
}

// Память подъёма конвейера. Кнопка «Выполнить» поднимает tmux-сессию, а имени в
// реестре у неё ещё нет: она назовётся сама, первым своим ходом, через
// несколько секунд. Адресовать панель этим разговором нечем, и до правки она
// вставала на адрес несуществующего чата и объявляла его протухшим («Чат не
// найден» сразу после удачного запуска, снимок пользователя). Тут ждёт имя
// tmux: по нему панель узнаёт родившийся диалог и переезжает на него сама.
// Память переживает перезагрузку вкладки, потому что опрос реестра умирает
// вместе с ней, а сессия поднимается своим ходом.
const LIFT_KEY = "devkit.chat.lift.";

// Дольше этого срока ожидание не живёт: клиент, вставший на вопросе в своём
// терминале, сессию так и не назовёт, и вечная плашка о подъёме врала бы.
const LIFT_LIVE = 15 * 60 * 1000;

function liftKey(project, addr) {
  return LIFT_KEY + project + "/" + addr;
}

function chatLiftSet(project, addr, tmux) {
  try {
    localStorage.setItem(liftKey(project, addr), JSON.stringify({ tmux, born: Date.now() }));
  } catch (err) {
    // приватный режим браузера: ожидание живёт до перезагрузки
  }
}

function chatLiftOf(project, addr) {
  const raw = chatLiftRec(project, addr);
  return raw ? String(raw.tmux) : "";
}

// Запись памяти подъёма целиком: имя tmux и момент подъёма. По моменту панель
// отличает разговор, родившийся от этого подъёма, от прежнего жильца того же
// имени (chatBornOf). Протухшая запись снимается тут же.
function chatLiftRec(project, addr) {
  try {
    const raw = JSON.parse(localStorage.getItem(liftKey(project, addr)) || "null");
    if (!raw || !raw.tmux) return null;
    if (Date.now() - (raw.born || 0) > LIFT_LIVE) {
      chatLiftDrop(project, addr);
      return null;
    }
    return raw;
  } catch (err) {
    return null;
  }
}

// Давность подъёма в миллисекундах: по ней таб сессий отличает «сессия ещё
// поднимается» от «сессии нет». Минус один значит, что подъёма не помним вовсе.
function chatLiftAge(project, addr) {
  try {
    const raw = JSON.parse(localStorage.getItem(liftKey(project, addr)) || "null");
    if (!raw || !raw.tmux || !raw.born) return -1;
    return Date.now() - raw.born;
  } catch (err) {
    return -1;
  }
}

function chatLiftDrop(project, addr) {
  try {
    localStorage.removeItem(liftKey(project, addr));
  } catch (err) {
    // см. chatLiftSet
  }
}

// Что делает удачный запуск с панелью: ничего. Прежде он открывал её сам, и
// человек, разбиравший итоги задачи в одном разговоре, вылетал из него, стоило
// нажать «Выполнить» у соседней задачи (замечание пользователя). Панель
// открывает человек, а запуск оставляет след: имя поднятой сессии ложится в
// память подъёма, и по ней кнопка чата этой задачи мягко моргает рамкой, пока
// работа идёт. Откроет человек чат задачи сам, панель встретит его тем же
// ожиданием подъёма, что и раньше.
function markRunLive(project, id, sess) {
  if (!sess) return;
  chatLiftSet(project, CHAT_NEW + ":" + id, sess);
}

// Пошла ли у задачи активность: её работа идёт прямо сейчас либо запуск был
// только что и сессия ещё поднимается. Второе видно памятью подъёма: между
// нажатием и первым ходом сессии проходят секунды, и всё это время экран обязан
// говорить, что нажатие сработало.
function taskLively(project, id, works) {
  if (!id) return false;
  if (workOnRun((works || []).find((x) => x.id === id))) return true;
  return Boolean(chatLiftOf(project, CHAT_NEW + ":" + id));
}

// Машинные имена состояний: их присылает сервер, и сравнивать с ними надо теми
// же словами, что он пишет.
const WORK_BUSY = "busy";
const WORK_WAIT = "waiting";

// Идёт ли ход в самой работе. Тот же вопрос, что rowOnRun задаёт строке доски,
// только строка получает ответ признаком сервера, а тут он читается прямо из
// состояния работы. Ожидание ответа человека это тоже идущий ход: сессия жива и
// пойдёт дальше с ответом.
function workOnRun(w) {
  return Boolean(w) && (w.live === WORK_BUSY || w.live === WORK_WAIT);
}

// Идущая работа задачи или записи накопителя, как её видит tmux. Отличается от
// taskLively тем, что памяти подъёма не спрашивает: та живёт четверть часа и
// после умершей сессии, и там, где решают «поднимать ли», нужна правда о tmux.
function workBusy(id, works) {
  const w = (works || shownWorks || []).find((x) => x.id === id);
  return workOnRun(w) ? w : null;
}

// Имя tmux идущей работы. По нему пустая панель находит сессию, которой ещё нет
// в списке чатов: реестр чатов собирается из транскриптов, и разговор
// появляется в нём с первой репликой агента, а работа видна в tmux сразу.
function workSession(id, works) {
  const w = workBusy(id, works);
  return (w && w.session) || "";
}

// Идущая headless-оболочка goal-run: работа цели, которую видно tmux-сессией
// goal-<ID>, а записи реестра у неё нет. Виток это `claude -p`, и хук старта
// имени окна от клиента без терминала не принимает (DK-673), поэтому признак
// подъёма дашбордом у такой работы пуст, а сессию называет замок оболочки.
//
// Живость транскрипта тут не спрашивается нарочно. Между ходами и на парковке
// вопросом виток кончился, живых чатов у цели нет, а цикл идёт и замок держит.
// Дверь, считавшая цикл по транскрипту, падала на дорогу задачи и поднимала
// вторую сессию рядом с ним (DK-1009, замечание ревью).
function goalShell(id, works) {
  if (!id) return null;
  const w = (works || shownWorks || []).find((x) => x.id === id && x.kind === "goal" &&
    x.via === "tmux" && !x.own && !x.talk);
  return w || null;
}

// chatBornOf ищет в списке разговор, родившийся от подъёма: имя tmux то же,
// а сам разговор заведён не раньше подъёма. Имя одно на многих жильцов подряд
// (chat-3 за день носят три разговора), и до записи хука старта список несёт
// его при прежнем, уже архивном разговоре: первый попавшийся с таким именем
// уводил панель в него, и реплики после первой шли мимо поднятой сессии
// (DK-851). Разговор без метки рождения тоже не годится: сверить его нечем.
// Запас в минуту покрывает расхождение часов вкладки и сервера. Архивная
// строка приезжает в общем массиве, и в кандидаты она не идёт.
const BORN_SLACK = 60 * 1000;

function chatBornOf(chats, tmux, lifted) {
  if (!tmux || !lifted) return null;
  // Из подходящих берётся самый свежий по рождению, а не первый в списке:
  // имя достаётся следующему разговору сразу за снятым, и прежний жилец,
  // заведённый меньше минуты назад, проходит запас. Порядок списка тут не
  // порука (замечание ревью).
  let best = null;
  for (const c of chats || []) {
    if (c.tmux !== tmux || c.archived || c.blank || !c.born) continue;
    const at = Date.parse(c.born);
    if (!(at >= lifted - BORN_SLACK)) continue;
    if (!best || at > Date.parse(best.born)) best = c;
  }
  return best;
}

// chatSewn ищет диалог, который родила застрявшая на адресе new реплика:
// узнавание общим помощником chatSewMatch. Пустой ответ значит, что сессия
// ещё не родилась либо реплика пропала вместе с tmux, и тогда пузырь честно
// остаётся held.
function chatSewn(project, addr, chats, byName = true) {
  for (const rec of echoRead(project, addr)) {
    if (rec.state !== "held" && rec.state !== "wait") continue;
    const hit = chatSewMatch(rec, chats, byName);
    if (hit) return hit.id;
  }
  return "";
}

// sameSaid сверяет заголовок диалога с отправленным текстом. Заголовок это
// первая строка первой реплики, обрезанная сервером с «...» на хвосте
// (firstLine в sessions.go), поэтому от отправленного берётся первая строка,
// у заголовка снимается многоточие, и сравнивается общая голова. Порог длины
// держит сверку от ложных пришиваний на коротких репликах вроде «да».
const SEW_MIN = 24;

function sameSaid(title, said) {
  let a = String(title || "").trim();
  if (a.endsWith("...")) a = a.slice(0, -3);
  const b = (String(said || "").split("\n", 1)[0] || "").trim();
  const n = Math.min(a.length, b.length);
  if (n < SEW_MIN) return false;
  return a.slice(0, n) === b.slice(0, n);
}

// chatSewMatch ищет разговор, к которому пришивается запись очереди
// исходящих. Ключи узнавания идут по убыванию силы: имя tmux-сессии подъёма,
// если персист его помнит (со сверкой рождения, chatBornOf), и сама первая
// реплика, ведь она уехала клиенту первым аргументом и легла в транскрипт
// первой, то есть стала заголовком диалога в списке. Набор ключей один на
// обоих потребителей, пришивание нерождённой двери (chatSewn) и разбор
// дверного ключа родившейся (echoSweep): сменись он в одном месте, запись
// разбиралась бы иначе, чем жила. Ключ byName отключает дорогу по имени:
// у незачатой записи имя tmux носит она сама, и по имени пришивает только
// сервер (grown), а сверка по тексту остаётся (раздел «Границы» постановки
// DK-851).
function chatSewMatch(rec, chats, byName = true) {
  const born = byName ? chatBornOf(chats, rec.tmux, rec.born) : null;
  if (born) return born;
  // Первая реплика сверяется со своим полем, а не с заголовком: заголовок
  // у диалога бывает от харнеса и с первой репликой не совпадает.
  return (chats || []).find((c) => !c.archived && !c.blank &&
    sameSaid(c.first || c.title, rec.wire || rec.text)) || null;
}

// Состояние переключателя фильтра по задаче живёт в localStorage: человек
// ставит его один раз под свою привычку, а не на каждое открытие окна.
const CHAT_FILTER_KEY = "devkit.chat.filter";
// Последняя выбранная модель: новый диалог заводится ею же, иначе выбор
// приходилось бы повторять на каждом «+».
const CHAT_MODEL_KEY = "devkit.chat.model";
// Что делать со скрытыми в архив: не показывать (умолчание), показывать вместе
// со всеми, показывать только их. Положение живёт в localStorage и переживает
// перезагрузку страницы: разбирают накопитель заходами, и выставлять вид списка
// заново на каждом заходе человеку незачем.
const CHAT_ARCH_KEY = "devkit.chat.arch";
const CHAT_ARCH_MODES = ["off", "all", "only"];
const CHAT_ARCH_WORD = {
  off: "Архивные скрыты: показать все",
  all: "Показаны все разговоры, включая архивные: оставить только архивные",
  only: "Показаны только архивные: вернуться к списку без них",
};

function chatFilterOn() {
  try {
    return localStorage.getItem(CHAT_FILTER_KEY) !== "0";
  } catch (err) {
    return true;
  }
}

function chatFilterSet(on) {
  try {
    localStorage.setItem(CHAT_FILTER_KEY, on ? "1" : "0");
  } catch (err) {
    // Приватный режим браузера запрещает запись: переключатель тогда живёт
    // до перезагрузки, и это лучше упавшего окна.
  }
}

function chatArchMode() {
  try {
    const got = localStorage.getItem(CHAT_ARCH_KEY);
    return CHAT_ARCH_MODES.includes(got) ? got : CHAT_ARCH_MODES[0];
  } catch (err) {
    return CHAT_ARCH_MODES[0];
  }
}

function chatArchSet(mode) {
  try {
    localStorage.setItem(CHAT_ARCH_KEY, mode);
  } catch (err) {
    // Приватный режим браузера запрещает запись: положение тогда живёт до
    // перезагрузки, и это лучше упавшего окна.
  }
}

// Кнопка одна, положений три, и ходят они по кругу в том порядке, в каком их
// спрашивают: сперва спрятать, потом посмотреть всё, потом разобрать сам архив.
function chatArchNext(mode) {
  const at = CHAT_ARCH_MODES.indexOf(mode);
  return CHAT_ARCH_MODES[(at + 1) % CHAT_ARCH_MODES.length];
}

// Вид списка по записям: все строки разом, только основные чаты записей либо
// только обсуждения, разговоры, основным чатом не служащие. Положение живёт в
// localStorage тем же порядком, что и кнопка архива: список разбирают
// заходами, и выставлять вид заново на каждом заходе человеку незачем.
const CHAT_KIND_KEY = "devkit.chat.kind";
const CHAT_KIND_MODES = ["all", "main", "talks"];
const CHAT_KIND_WORD = { all: "Все", main: "Основные", talks: "Обсуждения" };
const CHAT_KIND_TIP = {
  all: "Показаны все чаты: оставить только основные",
  main: "Показаны основные чаты записей: оставить только обсуждения",
  talks: "Показаны обсуждения: показать все чаты",
};

function chatKindMode() {
  try {
    const got = localStorage.getItem(CHAT_KIND_KEY);
    return CHAT_KIND_MODES.includes(got) ? got : CHAT_KIND_MODES[0];
  } catch (err) {
    return CHAT_KIND_MODES[0];
  }
}

function chatKindSet(mode) {
  try {
    localStorage.setItem(CHAT_KIND_KEY, mode);
  } catch (err) {
    // Приватный режим браузера запрещает запись: положение тогда живёт до
    // перезагрузки, и это лучше упавшего окна.
  }
}

function chatKindNext(mode) {
  const at = CHAT_KIND_MODES.indexOf(mode);
  return CHAT_KIND_MODES[(at + 1) % CHAT_KIND_MODES.length];
}

// chatArchShown режет список по выбранному положению кнопки. Пустой поиск
// (draw при !q) идёт через него, а набранный запрос (DK-726) режет список сам,
// мимо этой функции: положение кнопки прячет разговор только для глаза, а не
// от поиска, иначе убранное было бы недостижимо без кругового нажатия кнопки.
function chatArchShown(list, mode) {
  if (mode === "all") return list;
  if (mode === "only") return list.filter((c) => c.archived);
  return list.filter((c) => !c.archived);
}

// dropChat закрывает незачатую запись насовсем. Ручка отказывает записи с
// сессией и разговору с лентой, поэтому отказ тут не поломка, а слова о том,
// куда идти, и показать их надо человеку.
async function dropChat(project, sid) {
  const r = await api(chatsURL(project) + "/" + encodeURIComponent(sid) + "/drop",
    { method: "POST", body: {} });
  if (!r.ok) {
    sayResult(r.body.error || "запись не закрылась", true);
    return false;
  }
  chatDraftDiscard(sid);
  const key = "sid|" + sid;
  if (chatOpen === key) closeChatLive();
  const slot = chatPool.get(key);
  chatPool.delete(key);
  slot?.remove();
  return r.ok;
}

// archiveChat убирает разговор в архив и возвращает обратно той же ручкой.
// Живую сессию убранного снимает сервер, тут о ней речи нет.
async function archiveChat(project, sid, on) {
  const r = await api(chatsURL(project) + "/" + encodeURIComponent(sid) + "/archive",
    { method: "POST", body: { archived: on } });
  if (!r.ok) sayResult(r.body.error || "архив не записался", true);
  return r.ok;
}

// Выбор модели хранится парой «модель+подписка»: одно имя у двух подписок
// ничего не выбирает, и квота едет с именем от списка до подъёма (DK-1281).
// Прежняя запись была голым именем, и она читается как выбор без подписки.
function chatModelStored() {
  let raw = "";
  try {
    raw = localStorage.getItem(CHAT_MODEL_KEY);
  } catch (err) {
    raw = "";
  }
  try {
    const pick = JSON.parse(raw);
    if (pick && typeof pick.model === "string") {
      return {
        model: pick.model,
        harness: typeof pick.harness === "string" ? pick.harness : "",
        revision: Number.isFinite(pick.revision) ? pick.revision : 0,
      };
    }
  } catch (err) {
    // Голое имя из прежней записи читается как выбор без подписки.
  }
  return { model: raw || "opus", harness: "", revision: 0 };
}

function chatModelPref(models) {
  const { model, harness } = chatModelStored();
  if (models && models.length) {
    const available = models.find((m) =>
      (m.model === model || (m.replaces || []).includes(model)) &&
      (!harness || m.harness === harness)) ||
      models.find((m) => m.default) || models[0];
    return { model: available.model, harness: available.harness || "" };
  }
  return { model, harness };
}

let chatModelRevision = 0;
let chatModelAccepted = 0;

function chatModelNextRevision() {
  // Начала отсчёта разные у вкладок, вместе с timeOrigin время сравнимо.
  const now = typeof performance !== "undefined" && Number.isFinite(performance.timeOrigin)
    && typeof performance.now === "function" ? performance.timeOrigin + performance.now() : Date.now();
  // Часы могут вернуть тот же отсчёт. Следующий выбор старше уже
  // прочитанного даже при равном времени.
  const previous = Math.max(chatModelRevision, chatModelStored().revision);
  chatModelRevision = now > previous ? now : previous + 0.001;
  return chatModelRevision;
}

function chatModelSet(model, harness, revision) {
  // Пока ждали ответ /model, другая вкладка могла сохранить более свежую пару.
  if (revision <= chatModelAccepted || revision <= chatModelStored().revision) return;
  chatModelAccepted = revision;
  try {
    localStorage.setItem(CHAT_MODEL_KEY, JSON.stringify({ model, harness, revision }));
  } catch (err) {
    // см. chatFilterSet
  }
}

// Выбор глубины переживает перезагрузку вкладки и расходуется успешным ходом.
const chatEffortArm = new Map();
const chatEffortRevision = new Map();
const CHAT_EFFORT_KEY = "devkit.chat.effort.";

function chatEffortKey(project, addr) {
  return String(project || "") + "/" + String(addr || "");
}

function chatEffortOf(project, addr) {
  const key = chatEffortKey(project, addr);
  if (chatEffortArm.has(key)) return chatEffortArm.get(key);
  try { return sessionStorage.getItem(CHAT_EFFORT_KEY + key) || ""; }
  catch (err) { return ""; }
}

function chatEffortSet(project, addr, lv) {
  chatEffortStore(project, addr, {
    value: lv || "", revision: String(Date.now()) + "/" + String(Math.random()),
  });
}

function chatEffortStore(project, addr, { value, revision }) {
  const key = chatEffortKey(project, addr);
  if (value) {
    chatEffortArm.set(key, value);
    chatEffortRevision.set(key, revision);
    try {
      sessionStorage.setItem(CHAT_EFFORT_KEY + key + ".revision", revision);
      sessionStorage.setItem(CHAT_EFFORT_KEY + key, value);
    } catch (err) { /* Выбор работает и при запрете хранилища. */ }
    return;
  }
  chatEffortRevision.delete(key);
  try {
    sessionStorage.removeItem(CHAT_EFFORT_KEY + key);
    sessionStorage.removeItem(CHAT_EFFORT_KEY + key + ".revision");
    chatEffortArm.delete(key);
  } catch (err) {
    // Запрещённое хранилище может всё ещё держать прежний выбор.
    chatEffortArm.set(key, "");
  }
}

function chatEffortSnapshot(project, addr) {
  const value = chatEffortOf(project, addr);
  if (!value) return { value: "", revision: "" };
  const key = chatEffortKey(project, addr);
  let revision = chatEffortRevision.get(key) || "";
  if (!revision) {
    try { revision = sessionStorage.getItem(CHAT_EFFORT_KEY + key + ".revision") || ""; }
    catch (err) { /* Без хранилища ревизия живёт в памяти страницы. */ }
  }
  return { value, revision };
}

// Ответ расходует только свой выбор: даже повторный выбор того же уровня
// во время запроса уже принадлежит следующей реплике.
function chatEffortSpend(project, addr, sent) {
  const current = chatEffortSnapshot(project, addr);
  if (sent && sent.value && current.value === sent.value && current.revision === sent.revision) {
    chatEffortSet(project, addr, "");
  }
}

function chatsURL(project) {
  return "/api/projects/" + encodeURIComponent(project) + "/chats";
}

// Состояние окна чатов: список диалогов всей машины, выбранный диалог и
// задача, по которой список фильтруется. Список общий (?all=1), а не
// проектный: диалог ищут по всем проектам разом, и переключение на чужой не
// требует смены проекта доски. Приезжает он целиком и фильтруется на клиенте:
// переключатель фильтра тогда работает мгновенно, без похода на сервер.
async function chatState(project, addr, board, works, created) {
  const st = { addr, sid: "", task: "", chats: [], entry: null, note: "",
    error: "", models: [], fresh: false, lost: false, project, board };
  if (chatIsNew(addr)) {
    st.fresh = true;
    st.task = chatNewTask(addr);
  } else if (chatIsTask(addr)) {
    st.task = addr;
  } else if (addr && addr !== CHAT_BOARD) {
    st.sid = addr;
  }
  // Адрес записи спрашивает журнал назначений до списка: носитель основного
  // разговора называется ручкой адреса, и он едет в список флагом удержания,
  // чтобы разговор, ушедший глубже видимого окна, не выпал из него (LLD
  // DK-1422). Отказ ручки панель не роняет: без журнала адрес живёт прежней
  // дорогой списка.
  if (st.task && !st.fresh) {
    const m = await api("/api/projects/" + encodeURIComponent(project) +
      "/tasks/" + encodeURIComponent(st.task) + "/chat");
    if (m.ok && m.body && m.body.id) {
      st.main = m.body;
    }
    if (!m.ok || !boardRow(board, st.task)) {
      const d = await api("/api/projects/" + encodeURIComponent(project) +
        "/drafts/" + encodeURIComponent(st.task));
      if (d.ok && d.body) {
        st.draft = d.body;
        st.grooming = draftGrooming(works, st.task);
      }
    }
  }
  // Виток цели резолвируется до чтения списка: он скрыт из выдачи (DK-847) и
  // держится в окне флагом удержания, а удержание собирается из sid и самого
  // витка, которые к запросу уже обязан стоять. Резолвившийся позже адрес
  // ставил панель на sid без строки в списке, и шапка показывала обрубок
  // «чат <sid>» вместо заголовка витка (DK-938). Само открытие остаётся
  // разбору ниже: назначение из журнала, потом живой разговор (DK-446), и
  // только без них дверь открывает виток (DK-1009).
  const goalAddr = Boolean(st.task && !st.sid && !st.fresh && isGoalRow(board, st.task));
  const shell = isGoalRow(board, st.task) && !st.fresh ? goalShell(st.task, works) : null;
  const r = created ? { ok: true, body: created }
    : await api(chatsURL(project) + "?all=1" + chatKeepArg(st, shell));
  if (!r.ok) {
    st.error = r.body.error || "список чатов не прочитался";
    return st;
  }
  st.chats = r.body.chats || [];
  // Незачатый разговор: запись заведена кнопкой «+», сессии за ней ещё нет, и
  // поднимет её первая реплика. Адрес тут настоящий, серверный, а не общий на
  // всю вкладку «new»: таких разговоров человек заводит сколько угодно, у
  // каждого своя строка списка и свой набранный текст.
  const rec = addr ? st.chats.find((c) => c.id === addr && c.blank) : null;
  if (rec) {
    st.blank = addr;
    st.entry = rec;
    // Ленты у записи нет, и sid тут пустой: панель встречает человека тем же
    // экраном нового чата, каким встречала прежде, а поле ввода открыто.
    st.sid = "";
    st.fresh = true;
  }
  // Выросшая запись строкой не показывается: разговор уже стоит в списке своей
  // строкой, а запись осталась дорожным знаком для панели, которая на ней
  // стоит.
  st.chats = st.chats.filter((c) => !(c.blank && c.grown));
  st.note = r.body.note || "";
  // Окно списка: сервер отдаёт свежие разговоры плюс живые, а days говорит,
  // какое окно приехало, older говорит, что раньше есть ещё. Ниже по обоим
  // полям рисуется «показать раньше», и по days же поиск понимает, что список
  // приехал не весь.
  st.days = r.body.days || 0;
  st.older = Boolean(r.body.older);
  if (r.body.models) st.models = r.body.models;
  // Причина пустого выбора моделей: список приезжает от agentctl целиком, и
  // без него выбирать нечем. Молчание тут неотличимо от «моделей и правда одна»
  // (замечание пользователя: «нельзя поменять модель в новом чате»).
  st.modelsNote = r.body.models_note || "";
  // Пришивание застрявшего нового адреса: первая реплика уходила в чат,
  // которого ещё не было, сессия родилась позже (клиент стоял на вопросе в
  // своём терминале), а панель возвращалась на эфемерный адрес new и молчала,
  // хотя транскрипт давно жив. Родившийся диалог узнаётся по слову сервера,
  // по имени tmux со сверкой рождения либо по самой первой реплике, и панель
  // переезжает на живой sid прямо в этой сборке, без перерисовки.
  if (st.fresh) {
    // Подъём конвейера узнаётся тем же ключом, что и подъём с первой реплики:
    // именем tmux-сессии. Разница только в том, откуда имя взялось, из ответа
    // запуска или из персиста реплики.
    const liftRec = chatLiftRec(project, addr);
    const lift = liftRec ? String(liftRec.tmux) : "";
    // Пришивание сервер знает твёрже вкладки: он сам сверяет имя поднятой
    // tmux-сессии с реестром и помнит ID выросшей сессии. Дорога эта работает и
    // после перезагрузки, и в соседней вкладке, где памяти подъёма нет вовсе.
    // У записи по имени пришивает один сервер: имя tmux она носит сама, и
    // первый разговор списка с тем же именем это прежний его жилец, а не она
    // (DK-851, решение пользователя: панель переезжает кругом опроса позже,
    // зато в свой разговор). Сверка первой реплики по тексту у записи
    // остаётся запасной дорогой: не назвался клиент в реестре, и grown не
    // придёт никогда, а панель без неё стояла бы на записи вечно. Догадка по
    // имени остаётся подъёму без записи (адрес new конвейера и чата задачи),
    // и там она сверяет рождение разговора с моментом подъёма.
    let sewn = "";
    if (rec) sewn = rec.grown || chatSewn(project, addr, st.chats, false);
    else {
      const born = chatBornOf(st.chats, lift, liftRec && liftRec.born);
      sewn = born ? born.id : chatSewn(project, addr, st.chats);
    }
    if (!sewn && lift) st.lift = lift;
    if (sewn) {
      chatLiftDrop(project, addr);
      chatMove(project, addr, sewn);
      chatLastSet(sewn);
      history.replaceState({ chat: sewn }, "", "#" + chatBase() + "/chat/" + sewn);
      st.addr = sewn;
      st.sid = sewn;
      st.fresh = false;
      st.blank = "";
      st.entry = null;
      st.task = "";
    }
  }
  // Сессия записи поднимается: имя её tmux запись помнит сама, и плашка о
  // подъёме встаёт даже там, где памяти подъёма нет, в соседней вкладке или
  // после перезагрузки.
  if (st.blank && st.fresh && rec.tmux) st.lift = st.lift || rec.tmux;
  // Носитель из журнала сильнее памяти вкладки: адрес записи постоянный, и
  // открывается разговор, назначенный записи, а не тот, что открывали последним
  // (LLD DK-1422). Поднимающаяся сессия конвейера равна носителю: реплика туда
  // ушла бы вторым агентом, и панель ждёт её рождения плашкой подъёма, а не
  // объявляет адрес протухшим из-за транскрипта, которого ещё нет. Сервер
  // разрешает ключ окна в разговор жильца, и свой подъём вкладка узнаёт по имени
  // окна отдельным полем ручки, а не по виду самого ключа (DK-1521). Разрешённый
  // жилец открывает ленту и в поднимающей вкладке: разговор, рождённый этим
  // подъёмом, снимает память и замок, а прежний жилец окна держит плашку над
  // лентой, потому что реплика в него ушла бы вторым агентом рядом с
  // поднимающимся (DK-1523). Идущая работа без памяти подъёма держит замок тем
  // же полем окна. У цели
  // назначение живёт, пока идёт цикл: строка журнала переживает стоп-маркер и
  // называет кончившийся виток, а дверь стоящей цели поднимает свою сессию
  // первой репликой (DK-1009), поэтому цель берёт носителя только при живой
  // работе. Назначения нет, а строка стоит на доске и работы за ней нет: панель
  // показывает состояние записи без разговора, а не первый чат задачи из
  // памяти вкладки. Стоящей цели это не говорится: её дверь действует и без
  // назначения.
  const goalHere = isGoalRow(board, st.task);
  const goalRuns = Boolean(shell) ||
    (goalHere && workOnRun((works || []).find((x) => x.id === st.task)));
  if (st.main && !st.fresh && (!goalHere || (st.main.chat && goalRuns))) {
    const liftAddr = CHAT_NEW + ":" + st.task;
    const liftRec = chatLiftRec(project, liftAddr);
    const rise = (liftRec ? String(liftRec.tmux) : "") ||
      workSession(st.task, works);
    if (st.main.chat) {
      if (rise && st.main.chat === "tmux-" + rise) st.lift = rise;
      else if (rise && st.main.window === rise) {
        st.sid = st.main.chat;
        const grown = liftRec ? chatBornOf(st.chats, rise, liftRec.born) : null;
        if (grown && grown.id === st.main.chat) chatLiftDrop(project, liftAddr);
        else st.lift = rise;
      }
      else {
        // Носителем оформления второй записи из одного обсуждения бывает
        // незачатый разговор с готовым итогом постановки: он открывается
        // экраном нового чата с этим текстом, а не пустой лентой адреса
        // чужого вида (LLD DK-1422).
        const seeded = st.chats.find((c) => c.id === st.main.chat && c.blank);
        if (seeded) {
          st.blank = st.main.chat;
          st.entry = seeded;
          st.fresh = true;
          st.sid = "";
        } else st.sid = st.main.chat;
      }
    } else if (!rise && boardRow(board, st.task) && !goalHere) {
      // Разбор миграции приехал словами раздела и кандидатами: спорный случай
      // открывает выбор, и до решения человека ввод гасится (DK-1432). Раздел
      // «без разговоров» остаётся прежней плашкой запуска: выбирать не из чего,
      // и работа сама заведёт разговор.
      if (st.main.kind && st.main.kind !== "без разговоров") st.choice = st.main;
      else st.unassigned = true;
    }
  }
  // Задача адреса это фильтр, а не сам чат: открытый ею список показывает чаты
  // задачи. Открывается тот, в котором человек разговаривал последним, а если
  // такого нет или он пропал из списка, то свежий. Выбор по умолчанию ходит
  // только по своему проекту: общий список начинается с чужих разговоров, и
  // без этой оговорки панель доски открывала бы чат соседнего проекта.
  // Кандидатов по задаче даёт сама задача, а не chatVisible: тот слушает
  // переключатель фильтра списка, и с выключенным фильтром кнопка чата на
  // форме DK-459 открывала последний разговор всего проекта, чат DK-397
  // (живой случай). Нет у задачи своих диалогов, значит пустой sid, и панель
  // открывает новый чат с её привязкой.
  // Адрес цели выбирает только живой разговор: цель ведут и живым чатом
  // дашборда (DK-446), и реплика тогда идёт в него. Кончившийся чат задачи
  // это чей-то груминг, реплика подняла бы его резюмом. У цели без живого
  // разговора и без истории дверь открывает пустую панель. Первая реплика
  // поднимет новую сессию цели (DK-1009). Идущую оболочку цикла кнопка
  // открывает по sid, резолв стоит выше, у чтения списка.
  if (!st.sid && !st.fresh && !st.unassigned) {
    const list = (st.task ? st.chats.filter((c) => (c.tasks || []).includes(st.task))
      : chatVisible(st)).filter((c) => !c.project || c.project === project)
      .filter((c) => !goalAddr || c.state === "live");
    const want = st.task ? chatTaskLast(st.task) : "";
    const kept = want && list.find((c) => c.id === want);
    if (kept) st.sid = kept.id;
    else if (list.length) st.sid = list[0].id;
  }
  // Живого разговора у цели не нашлось, а цикл идёт оболочкой goal-run: дверь
  // открывает её виток по имени из замка, и реплика уходит ручкой цели. Виток
  // между ходами мёртв, в список живых он не попадает, и без этой ветки панель
  // шла дальше дорогой задачи: второй сессией рядом с циклом либо вечной
  // плашкой подъёма над запертым полем (DK-1009, замечание ревью). Носитель из
  // журнала называет тот же виток, и названная им панель остаётся у ручке цели.
  // Свежей записи виток не открывают: она ждёт свою сессию.
  if (shell && shell.session && !st.sid && !st.fresh) st.sid = shell.session;
  // Память подъёма живёт не только у адреса new: разбор записи накопителя
  // поднимают кнопкой её строки, а чат по ней открывают тем же ID, каким
  // открывают чат задачи. Панель с привязкой и без диалога ждёт ровно ту же
  // сессию, что и адрес new, и плашка с запертым полем ей нужна та же.
  // Незачатой записи это не касается: она ждёт свою сессию, а не работу задачи,
  // и запирать поле ввода из-за чужого конвейера ей не за что.
  // Идущий цикл цели сюда не попадает: сессии он не ждёт, и плашка подъёма
  // заперла бы поле ввода насовсем.
  if (!st.sid && st.task && !st.lift && !st.blank && !shell) {
    st.lift = chatLiftOf(project, CHAT_NEW + ":" + st.task) ||
      workSession(st.task, works);
  }
  // Исход подъёма, кончившегося смертью: слова о нём стоят в панели вместо
  // обещания «сессия вот-вот назовётся». Память подъёма к этому времени уже
  // снята, и ждать панели больше нечего (DK-728).
  st.dead = st.sid ? null : chatDeadOf(project, st.addr || addr);
  if (goalAddr && !goalRuns && !st.sid && !st.lift && !st.fresh) {
    // Виток goal-run пишет в журнал свой ID сессии до первого сообщения.
    // Ключи окон и незачатых чатов не адресуют архив витков.
    st.archive = (st.main?.segments || []).filter((seg) =>
      seg.source === "работа" && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i.test(seg.chat));
  }
  if (!st.entry) st.entry = st.chats.find((c) => c.id === st.sid) || null;
  // Адрес склеенного захода ведёт на его строку (DK-723). Заходы одного окна
  // это один разговор, своей строки у склеенного захода больше нет, и старая
  // ссылка либо память вкладки открывают голову с полной историей. Заход
  // старше потолка склейки в поле past не попадает, стоит в списке своей
  // строкой и открывается сам собой.
  if (st.sid && !st.entry) {
    const glued = st.chats.find((c) => (c.past || []).some((p) => p.id === st.sid));
    if (glued) {
      chatLastSet(glued.id);
      history.replaceState({ chat: glued.id }, "", "#" + chatBase() + "/chat/" + glued.id);
      st.addr = glued.id;
      st.sid = glued.id;
      st.entry = glued;
    }
  }
  // Проект самого разговора: список общий по машине, и открытый чат бывает не
  // из того проекта, что стоит на доске. Все ручки чата (лента, реплика, стоп,
  // модель, вложение) адресуются его проектом, а не проектом доски.
  st.project = (st.entry && st.entry.project) || project;
  if (st.project !== project) st.board = null;
  // Адрес, которого нет в списке, это одно из двух: старый разговор глубже
  // видимого верха (транскрипт на диске есть, лента откроется) либо протухшая
  // память (чат снят, сессия умерла или так и не родилась, как у клиента,
  // вставшего на вопросе доверия в терминале). Различает их точечная проба
  // ленты: решать по одному списку значило бы хоронить старые разговоры.
  if (st.sid && !st.entry) {
    const probe = await api(sessionURL(project, st.sid) + "?n=1");
    st.lost = !probe.ok;
    // Протухший адрес уходит из памяти панели сразу: иначе человек возвращался
    // бы на «Чат не найден» при каждом входе в проект.
    if (st.lost && chatLast() === st.addr) chatLastSet("");
    // Несобравшийся ключ носителя записи протухшим адресом не считается (LLD
    // DK-1422, решение 4): панель стоит на назначении из журнала, голова могла
    // уйти передачей, простоем или остановом, а запись остаётся адресатом
    // доставки. Ввод по мёртвой голове не гаснет, реплика уйдёт во вход записи.
    st.carrier = Boolean(st.lost && st.main && st.main.chat && st.sid === st.main.chat);
    if (st.carrier) st.lost = false;
  }
  // Задача берётся у самого диалога, когда адрес её не назвал: по ней
  // подписывается шапка и заводится следующий диалог в том же дереве.
  // Виток цели называет свою цель сам (поле goal): задач он трогает много, и
  // первая из них увела бы шапку и реплику к чужой строке.
  if (st.entry && st.entry.goal) st.task = st.entry.goal;
  if (!st.task && st.entry && (st.entry.tasks || []).length) st.task = st.entry.tasks[0];
  // Задача панели живёт только на своей доске: хвост адреса переживает смену
  // проекта, и задача devkit не должна ехать ни в шапку, ни в заказ нового
  // чата соседнего проекта (живой случай: «+» в it-road-course поднимал
  // chat-DK-397-2 с чужой привязкой). Чужая задача узнаётся по префиксу доски;
  // доска без префикса судить не берётся и оставляет всё как есть.
  const prefix = board && board.prefix ? String(board.prefix).toUpperCase() + "-" : "";
  if (st.task && prefix && !st.task.toUpperCase().startsWith(prefix)) st.task = "";
  if (st.task) {
    const turn = Boolean(st.entry && st.entry.goal === st.task);
    st.isGoal = turn || isGoalRow(board, st.task);
    // Ручка цели осталась за одной дорогой, за идущей оболочкой goal-run
    // (DK-1009): её транскрипт это `claude -p`, реплику туда вносит подхват
    // chat-in.py из «Входящих» файла цели, а /say поднял бы рядом второго
    // агента. Идёт она или нет, говорит работа цели, а не живость витка:
    // адрес цели при живом замке ведёт той же ручкой, даже когда виток между
    // ходами кончился. Ручке принадлежит и панель на носителе из журнала,
    // пока тот называет виток, а не tmux-окно ступени чата: строка с именем
    // окна доезжает голове безадресно, вход записи ей роднее, и окно узнаётся
    // полем окна даже после разрешения ключа в жильца (DK-1521). Всё прочее у
    // цели идёт дорогой задачи: живой разговор открывается, а без него первая
    // реплика поднимает сессию с привязкой к цели.
    st.goal = turn || (shell && shell.session === st.sid) ||
      (goalRuns && st.main && st.main.chat === st.sid &&
        !st.main.chat.startsWith("tmux-") && !st.main.window) ? st.task : "";
    const row = boardRow(board, st.task);
    st.title = row ? row.title : "";
    // Ожидание человека едет в панель вместе с задачей: пока строка стоит с
    // вопросом, ответить ей больше неоткуда, а живой сессии у неё нет.
    st.wait = row ? row.waiting : null;
  }
  return st;
}

// Задача, с которой заводят следующий разговор кнопкой «+». Она не та же, что
// задача панели: та живёт доской, по которой открыт экран, и гаснет у чужого
// префикса, а тут спрашивают самого собеседника, чей это разговор. Разговор
// заводится в проекте самого собеседника, поэтому чужой задаче тут взяться
// неоткуда. Живой случай: чат дашборда шёл по XR-005 на доске с префиксом DK,
// и «+» молча заводил свободный чат, не спросив вида (жалоба пользователя).
function chatMakeTask(st) {
  if (st.task) return st.task;
  const own = st.entry && (st.entry.tasks || [])[0];
  return own || "";
}

// Разговоры, которые остаются в списке любого возраста: открытый панелью и
// последний разговор задачи. Окно режет список по свежести, и без этой
// оговорки адрес старой беседы выпадал бы из выпадашки, а кнопка задачи
// заводила бы новый чат вместо её собственного.
function chatKeepArg(st, shell) {
  const keep = [];
  if (st.sid) keep.push(st.sid);
  const last = st.task ? chatTaskLast(st.task) : "";
  if (last && !keep.includes(last)) keep.push(last);
  // Носитель записи из журнала назначений держится в окне списка наравне с
  // открытым разговором: основной чат записи стареет вместе с историей, а
  // адрес записи открывает именно его (LLD DK-1422).
  const bound = st.main && st.main.chat ? st.main.chat : "";
  if (bound && !keep.includes(bound)) keep.push(bound);
  // Виток цели держится тем же запросом: в выдачу он попадает только
  // удержанием, а резолвится до чтения списка (DK-938).
  const goalTurn = shell && shell.session ? shell.session : "";
  if (goalTurn && !keep.includes(goalTurn)) keep.push(goalTurn);
  return keep.length ? "&keep=" + encodeURIComponent(keep.join(",")) : "";
}

// Лестница окон списка: первую ступень называет сервер (трое суток), а дальше
// «показать раньше» ведёт по этим, и последняя это весь список машины. Порог
// первого окна тут не повторяется нарочно, он живёт одним местом на сервере.
const CHAT_WINDOW_DAYS = [7, 30, 0];

function chatMoreDays(days) {
  for (const step of CHAT_WINDOW_DAYS) {
    if (step === 0 || step > days) return step;
  }
  return 0;
}

// chatLoadWindow перечитывает список другим окном: нулём приезжает весь список
// машины, им живут и поиск, и последняя ступень «показать раньше». includeHidden
// достаёт вдобавок записи, поднятые без человека (DK-847): список их не
// показывает никогда, а найденные текстом остаются найденными, а не пропадают
// без следа.
async function chatLoadWindow(project, st, days, includeHidden) {
  const r = await api(chatsURL(project) + "?all=1&days=" + days + chatKeepArg(st) +
    (includeHidden ? "&hidden=1" : ""));
  if (!r.ok) return false;
  st.chats = (r.body.chats || []).filter((c) => !(c.blank && c.grown));
  st.note = r.body.note || "";
  st.days = r.body.days || 0;
  st.older = Boolean(r.body.older);
  return true;
}

// Заголовок дня в списке разговоров: сегодня и вчера словами, дальше датой.
// Год приписывается только к чужому году: транскрипты с машины не исчезают, в
// глубине списка лежат и прошлогодние разговоры, а у свежих год это шум.
// Месяцы и ключ дня общие с лентой уведомителя, второго календаря панель не
// заводит.
function chatDayHead(day) {
  const parts = String(day || "").split("-");
  if (parts.length !== 3) return "без времени";
  const now = new Date();
  if (day === isoDay(now)) return "сегодня";
  if (day === isoDay(new Date(now.getTime() - 86400000))) return "вчера";
  const said = Number(parts[2]) + " " + (MONTHS[Number(parts[1]) - 1] || "");
  return Number(parts[0]) === now.getFullYear() ? said : said + " " + parts[0];
}

// chatGroups раскладывает список по группам: открытый чат своей группой
// сверху, до него не надо долистывать, под ним подписанная группа активных,
// а дальше группы по дням, сегодня, вчера и датой. Подпись у активных не
// лишняя: без неё трёхдневный живой чат вставал выше сегодняшнего мёртвого, и
// заголовок «сегодня» уезжал вниз, будто сортировка сбоила, хотя порядок по
// времени был верным всегда (замечание пользователя, разбор DK-656).
function chatGroups(list, current) {
  const out = [];
  const rest = current ? list.filter((c) => c.id !== current) : list;
  const top = current ? list.find((c) => c.id === current) : null;
  if (top) out.push({ head: "открытый чат", rows: [top] });
  const live = rest.filter((c) => c.state === "live");
  if (live.length) out.push({ head: "активные", rows: live });
  let day = null;
  let bag = null;
  for (const c of rest) {
    if (c.state === "live") continue;
    const key = c.mtime ? isoDay(new Date(c.mtime)) : "";
    if (!bag || key !== day) {
      day = key;
      bag = { head: chatDayHead(key), rows: [] };
      out.push(bag);
    }
    bag.rows.push(c);
  }
  return out;
}

// Что видно в списке: все диалоги проекта либо только диалоги задачи, если
// адрес её назвал и фильтр включён.
function chatVisible(st) {
  if (!st.task || !chatFilterOn()) return st.chats;
  return st.chats.filter((c) => (c.tasks || []).includes(st.task));
}

// Состояние диалога словами. Три штуки, и все три меняют то, что будет с
// репликой: живому агенту она уйдёт в процесс, кончившемуся поднимет резюм, а
// в окно vscode дашборду писать нечем.
const CHAT_STATE_WORD = {
  live: "ждёт реплики",
  vscode: "в vscode",
  dead: "процесса нет",
  // Четвёртое состояние это заведённый, но не начатый разговор: сессии за ним
  // нет и не было, поднимет её первая реплика человека.
  blank: "не начат",
};

// Заголовок диалога: первая реплика человека, обрезанная, как это делает
// расширение Claude Code для vscode. Имени диалог не требует.
// Полное название подсказкой: заголовки задач и чатов режутся многоточием
// почти всегда, и прочитать обрезанное было негде. Ставится она всегда, а не
// по замеру ширины: замер стоит перерисовки, а лишняя подсказка не мешает.
function withFull(node, text) {
  const said = String(text || "").trim();
  if (said) node.title = said;
  return node;
}

function chatTitle(c) {
  // Пустого аргумента у живых вызовов не осталось (шапка разбирает состояния
  // сама), но на всякий пожарный слова отсутствия тут больше не живут.
  if (!c) return "Чат не найден";
  // В незачатом разговоре не сказано ни слова, и заголовку взяться неоткуда:
  // строка называется тем, чем она человеку и является.
  if (c.blank) return "Новый чат";
  const t = (c.title || "").trim();
  if (t) return t.length > 70 ? t.slice(0, 70) + "..." : t;
  return "чат " + c.id.slice(0, 8);
}

// chatTitleTask достаёт ID задачи, которым начинается заголовок разговора
// («DK-1120 работа», «DK-1120 груминг»): дашборд называет так головы с
// известным предметом (DK-879), номер первым, и чип с тем же ID дублировал
// бы его в той же строке. Спрашивается только у чата с полем titleNamed:
// его заголовок поставил дашборд или человек (custom-title, флаг --name),
// а не эвристика по тексту первой реплики. Без этой сверки свободный чат со
// случайно совпавшим ai-title терял бы чип задачи по одному текстовому
// совпадению (замечание ревью). Пусто, значит заголовок номера не несёт
// либо назван не дашбордом, и все чипы задач рисуются как обычно.
function chatTitleTask(c) {
  if (!c || !c.titleNamed) return "";
  const m = /^([A-ZА-Я][A-ZА-Я0-9]*-\d+)\b/.exec(c.title || "");
  return m ? m[1] : "";
}

function chatWhen(c) {
  return c.mtime ? localDay(c.mtime) + ", " + localTime(c.mtime) : "";
}

// Кнопка уборки в архив: стоит в самой строке, потому что убирают пачкой и как
// раз из списка, и ходить за этим в панель значило бы открывать каждый разговор
// по очереди (замечание пользователя про десяток отработавших чатов).
function chatArchBtn(project, c, done) {
  const put = el("button", "cdarch");
  put.append(icon(c.archived ? "i-out" : "i-box"));
  put.title = c.archived ? "Вернуть из архива" : "Убрать в архив";
  put.setAttribute("aria-label", put.title);
  // Уборка живого разговора снимает его сессию с машины, и спрашивается это
  // вторым нажатием, как и всякое другое снятие сессии в панели. Записи без
  // процесса вопрос не задаётся: терять там нечего (решение пользователя).
  let armed = !chatArchAsks(c);
  put.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (!armed) {
      armed = true;
      put.classList.add("armed");
      withTip(put, "Точно убрать в архив? Сессия снимется с машины. Разговор " +
        "останется в архиве и вернётся оттуда подъёмом резюмом.");
      put.setAttribute("aria-label", "Точно убрать в архив: сессия снимется");
      return;
    }
    const on = !c.archived;
    // Строка уходит сразу, не дожидаясь ответа: ответ тут только про запись,
    // а список уже показывает то, что человек попросил. Кличка перемены
    // (archived или restored) идёт вместе с ID: список держит строку на месте
    // до следующего открытия, а панель текущего разговора при уборке
    // переключается на следующий (развилки DK-656).
    c.archived = on;
    if (done) done(c.id, on ? "archived" : "restored");
    archiveChat(project, c.id, on).then((ok) => {
      if (ok) return;
      c.archived = !on;
      if (done) done(c.id, on ? "restored" : "archived");
    });
  });
  return put;
}

// chatArchAsks отвечает, спрашивать ли перед уборкой. Спрашивается только у
// живого разговора и только на пути в архив: возврат из архива ничего не
// снимает, а у записи без процесса снимать нечего.
function chatArchAsks(c) {
  if (!c || c.archived) return false;
  return c.state === "live" || Boolean(c.sock) || Boolean(c.pid);
}

// Кнопка закрытия незачатой записи. Пустую она закрывает первым же нажатием:
// терять там нечего. Запись с набранным текстом сперва спрашивает, и вопрос
// стоит там же, где ответ, подсказкой на взведённой кнопке: текст человек писал
// руками, и молчаливая потеря его была бы хуже лишнего нажатия.
function chatDropBtn(project, c, done) {
  const btn = el("button", "cdarch cdrop-x");
  btn.append(icon("close"));
  const said = c.draft ? "Закрыть запись: в ней остался набранный текст"
    : "Закрыть пустую запись";
  btn.title = said;
  btn.setAttribute("aria-label", said);
  let armed = !c.draft;
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (!armed) {
      armed = true;
      btn.classList.add("armed");
      withTip(btn, "Точно закрыть? Набранный текст пропадёт вместе с записью.");
      btn.setAttribute("aria-label", "Точно закрыть запись с текстом");
      return;
    }
    btn.disabled = true;
    dropChat(project, c.id).then((ok) => {
      btn.disabled = false;
      if (ok && done) done(c.id, "dropped");
    }).catch(console.error);
  });
  return btn;
}

// Строка выпадающего списка: заголовок, время, состояние и задачи, которых
// разговор касался. Задач бывает несколько: одна сессия двигает не одну
// строку, и привязка тут один ко многим.
function chatOption(project, c, current, done) {
  const row = el("div", "cdrow" + (c.id === current ? " on" : "") + (c.archived ? " arch" : ""));
  row.append(withFull(el("b", "", chatTitle(c)), chatTitle(c)));
  // Строка записи строится на лету из доски и журнала назначений, и своих
  // кнопок у неё нет: архивировать в ней нечего, а убирается она сама, когда
  // у записи не остаётся назначенного разговора.
  if (!c.main) {
    // Незачатую запись закрывают насовсем, а не прячут в архив: хранить в ней
    // нечего, и архив оставил бы тот же мусор, только за ширмой («закрыть их я не
    // могу, просто нет такой возможности», замечание пользователя). Запись с
    // сессией и разговор с лентой уходят прежней дорогой, архивом: там есть что
    // хранить, а живую сессию закрытие не трогает.
    if (c.blank && !c.grown && !c.tmux) {
      row.append(chatDropBtn(project, c, done));
    } else {
      row.append(chatArchBtn(project, c, done));
    }
  }
  const chips = el("div", "cchips");
  // Принадлежность видна первой: список общий по машине, и без имени проекта
  // строки разных досок неотличимы. Свой проект тоже назван, пустое место у
  // части строк читалось бы пропажей.
  chips.append(el("span", "chip c-proj", c.project || project));
  // Строка основного чата называет запись, а не разговор: принадлежность цели,
  // вид записи и её стадия стоят рядом с состоянием, и список отвечает, что за
  // запись и где она стоит (LLD DK-1422, решение 6).
  if (c.main) {
    if (c.goalOf) {
      const goal = el("span", "chip clicky", c.goalOf);
      goal.title = "Основной чат цели " + c.goalOf;
      goal.addEventListener("click", (ev) => {
        ev.stopPropagation();
        chatDropShut();
        openChat(chatAddr(c.project || project, c.goalOf));
      });
      chips.append(goal);
    }
    if (c.kind) chips.append(el("span", "chip", c.kind));
    if (c.stage) chips.append(el("span", "chip", c.stage));
  }
  // Живой чат различается занятостью: работает агент или ждёт реплики. У
  // занятого рядом идут минуты хода (DK-893): без них «активна» одинаково
  // выглядит и у хода, начатого секунду назад, и у получасового, а открывать
  // разговор ради этого дорого.
  const busyNow = c.state === "live" && !c.idle;
  chips.append(el("span", "chip" + (busyNow ? " c-run" : ""),
    busyNow
      ? LIVE_WORD.busy + (c.sec ? ", " + turnMinWord(c.sec) : "")
      : CHAT_STATE_WORD[c.state] || c.state));
  // Кончившаяся подписка (DK-647): выпадающий список это то место, где
  // человек видит все разговоры разом, и молчащий чат обязан отличаться от
  // просто занятого агента до открытия панели.
  if (c.quota) chips.append(el("span", "chip c-quota", c.quota));
  if (c.archived) chips.append(el("span", "chip", "в архиве"));
  // Найденный поиском (DK-847): в обычном списке такой строки не бывает, а
  // без клейма находка читалась бы разговором человека, хотя её поднял
  // конвейер, прогон проверки или цикл цели.
  if (c.hidden) chips.append(el("span", "chip", "поднято без человека"));
  if (c.model) chips.append(el("span", "chip", c.model));
  // Заходы одного окна стоят одной строкой (DK-723). Конвейер задачи
  // останавливается потолком проходов и воронкой молчания, кнопка поднимает
  // новую сессию под тем же именем окна, и прежде каждый перезапуск вставал в
  // список своей строкой с тем же заголовком. Число говорит, что лента строки
  // склеена из нескольких заходов, а один заход подписи не просит.
  if ((c.past || []).length) {
    chips.append(el("span", "chip", "заходов: " + (c.past.length + 1)));
  }
  // Номер, которым уже начинается заголовок, чипом не повторяется (DK-879):
  // он один раз стоит там, где читается и ищется, а чип остаётся у задач,
  // которых заголовок не назвал. На телефоне полоса и так сжата (style.css),
  // и чипов задач видно не больше трёх: четвёртый занял бы третью строку.
  const titleTask = chatTitleTask(c);
  const taskChips = (c.tasks || []).filter((t) => t !== titleTask);
  const taskLimit = phoneScreen() ? 3 : 4;
  for (const t of taskChips.slice(0, taskLimit)) chips.append(el("span", "chip", t));
  if (c.harness) chips.append(el("span", "chip", c.harness));
  row.append(chips);
  row.append(el("span", "cfirst", chatWhen(c) + (c.tree ? ", " + c.tree : "")));
  row.addEventListener("click", () => {
    chatDropShut();
    // Разговор чужого проекта открывается со своим проектом в адресе: панель
    // это хвост, и смены проекта доски переход не требует.
    const foreign = c.project && c.project !== project;
    switchChat(foreign ? c.project + CHAT_PROJ_SEP + c.id : c.id);
  });
  return row;
}

// Выпадающий список открыт: узел живёт при шапке, а не при документе, чтобы
// закрытие панели уносило его с собой.
let chatDrop = null;
let chatDropHeld = null;

function chatDropShut() {
  popupDrop(chatDropHeld);
  chatDropHeld = null;
  if (chatDrop) {
    chatDrop.remove();
    chatDrop = null;
  }
}

// chatDropSet ставит открытый список на общий учёт всплывашек: закрывают его
// те же три пути, что список кольца и выбор подписки.
function chatDropSet(node) {
  chatDrop = node;
  chatDropHeld = popupHold(node, chatDropShut);
}

// chatPanelNext выбирает разговор для панели, когда открытый ею чат ушёл в
// архив: свой список задачи, если задачу назвал адрес панели, иначе весь
// список тем же проектом, что и сама панель, без только что убранного и без
// архивных. Нет ни одного, значит панели открывать нечего, и она уходит на
// новый чат (развилка DK-656: второй заход в список после уборки не нужен).
//
// Сужение смотрит на адрес, а не на st.task: задача приезжает и от самого
// разговора (поле tasks), а она есть почти у каждого. У задачи обычно один
// чат, замены среди её чатов не находилось, и панель уходила в «Новый чат»
// при полном списке проекта (замечание пользователя, разбор DK-970).
// Кандидаты берутся из st.chats, а не из chatVisible: тот сам режет список по
// st.task, пока включён тумблер фильтра, а включён он по умолчанию.
function chatPanelNext(project, st, goneId) {
  const only = chatIsTask(st.addr) ? st.addr : chatNewTask(st.addr);
  const scoped = only ? st.chats.filter((c) => (c.tasks || []).includes(only)) : st.chats;
  // Носитель, служащий отрезком записи, кандидатом не становится: его строку
  // заменила строка самой записи, и панель уходит на разговор, а не на адрес
  // записи, с которого она только что ушла.
  const rest = scoped.filter((c) => (!c.project || c.project === project) &&
    c.id !== goneId && !c.archived && !c.carrier);
  return rest.length ? rest[0].id : CHAT_NEW;
}

// Список с поиском: поле сверху, дальше строки всех диалогов машины. Поиск
// идёт по заголовку, по ID сессии, по задачам и по имени проекта, потому что
// ищут диалог всеми четырьмя способами. Фильтр по задаче панели это стартовое
// состояние того же поиска, а не жёсткая отсечка: стереть запрос значит
// увидеть весь список.
// again значит переоткрытие своей же рукой (тумблер фильтра): состав списка
// правится на месте, и ходить за перечнем заново тут не за чем.
function chatDropOpen(project, st, anchor, again) {
  chatDropShut();
  popupsShut(null);
  const box = el("div", "cdrop");
  const top = el("div", "cdtop");
  const find = el("input");
  find.type = "text";
  find.placeholder = "Поиск чата";
  find.setAttribute("aria-label", "Поиск чата");
  if (st.task && chatFilterOn()) find.value = st.task;
  // Архивные показывает кнопка справа от поиска: три её положения это три
  // разных списка, и поиск идёт по тому, который выбран.
  const arch = el("button", "cdarchbtn");
  const paintArch = () => {
    const mode = chatArchMode();
    arch.replaceChildren(icon("i-box"));
    arch.className = "cdarchbtn" + (mode === "off" ? "" : " on");
    arch.title = CHAT_ARCH_WORD[mode];
    arch.setAttribute("aria-label", arch.title);
    arch.setAttribute("data-mode", mode);
  };
  // Кнопка вида списка ходит по кругу «Все», «Основные», «Обсуждения» и
  // подписана самим положением: слова короче значка архива, и место под них
  // в шапке есть.
  const kindBtn = el("button", "cdkindbtn");
  const paintKind = () => {
    const mode = chatKindMode();
    kindBtn.textContent = CHAT_KIND_WORD[mode];
    kindBtn.className = "cdkindbtn" + (mode === "all" ? "" : " on");
    kindBtn.title = CHAT_KIND_TIP[mode];
    kindBtn.setAttribute("aria-label", kindBtn.title);
  };
  const rows = el("div", "cdrows");
  // Открытым чатом список называет строку записи, когда панель стоит на её
  // носителе: строку носителя список не рисует, и прижатие самого sid теряло
  // бы группу «открытый чат» и подсветку текущей строки на адресе записи
  // (LLD DK-1422, решение 6). Цель ходит своей дорогой: её носителя журнал
  // пока не называет, и панель на цели стоит на витке.
  const cur = st.main && st.main.id && st.main.chat && st.sid === st.main.chat
    ? st.main.id : st.sid;
  // Догрузка идёт одна за раз: поиск и «показать раньше» ходят за одним и тем
  // же списком, и два запроса подряд перезаписывали бы друг друга.
  let loading = false;
  // Перечитывание списка тем же окном идёт своим счётом: fresh сторожит от
  // двойного запроса, а rewarm держит слова о перечитке, пока ответ в полёте.
  // Первый взгляд на список рисуется из состояния слота, и без строки человек
  // не отличит подтверждённый состав от памяти вкладки. Открытие с again
  // перечитку не заводит и строки не пишет.
  let fresh = false;
  let rewarm = !again;
  // Порядок строк замирает, пока список открыт: без замера уборка пачкой
  // переставляла соседей под курсором на каждое нажатие («уборка гасит строку
  // на месте», развилка автора DK-656). Место замеряется первой отрисовкой, а
  // новое (поиск, «показать раньше») встаёт в конец своей группы.
  let order = null;
  const freezeOrder = (list) => {
    if (order) return;
    order = new Map();
    list.forEach((c, i) => order.set(c.id, i));
  };
  // ID, тронутый уборкой в этом открытии, с тем значением архива, что видел
  // человек: строка остаётся в списке гашёной (клеймом «в архиве» и
  // потускневшей рамкой) до следующего открытия, каким бы ни было положение
  // кнопки архива, а не выкидывается сразу. Значение держит клиент, а не
  // свежий ответ сервера: перечитка списка идёт следом за уборкой, не дожидаясь
  // её собственного ответа, и более быстрый GET мог обогнать ещё не
  // подтверждённый POST, вернув старое значение и погасив строку раньше
  // времени.
  const justToggled = new Map();
  const draw = () => {
    const q = find.value.trim().toLowerCase();
    paintArch();
    paintKind();
    for (const [id, wanted] of justToggled) {
      const c = st.chats.find((x) => x.id === id);
      if (c) c.archived = wanted;
    }
    // Положение кнопки архива режет список только при пустом запросе: набранный
    // текст ищет по всей машине мимо кнопки (DK-726), а найденную архивную
    // строку помечает клеймом «в архиве» сам chatOption.
    // Скрытые (DK-847) попадают в st.chats только заходом поиска (хвост
    // остаётся в состоянии до следующего открытия панели) и в пустом запросе
    // им делать нечего: список без q это обычный вид, а не выдача поиска.
    let list = q ? st.chats : chatArchShown(st.chats, chatArchMode()).filter((c) => !c.hidden);
    // Вид списка режет его на основные чаты записей и обсуждения тем же
    // кругом, что и кнопка архива: состав решает человек под свою привычку, а
    // набранный запрос ищет по всей машине мимо вида, как и мимо архива.
    const kind = chatKindMode();
    if (!q && kind !== "all") {
      const main = kind === "main";
      list = list.filter((c) => Boolean(c.main) === main);
    }
    if (!q) {
      const have = new Set(list.map((c) => c.id));
      const pin = (id) => {
        if (!id || have.has(id)) return;
        const c = st.chats.find((x) => x.id === id);
        if (c) { list.push(c); have.add(id); }
      };
      for (const id of justToggled.keys()) pin(id);
      pin(cur);
    }
    // Носитель, служащий отрезком основного чата записи, отдельной строкой не
    // стоит (LLD DK-1422): сервер держит его в ответе для панели на адресе
    // записи, а список не рисует его ни видом, ни поиском.
    list = list.filter((c) => !c.carrier);
    list = list.filter((c) => {
      if (!q) return true;
      return (c.title || "").toLowerCase().includes(q) ||
        c.id.toLowerCase().includes(q) ||
        (c.tasks || []).join(" ").toLowerCase().includes(q) ||
        (c.project || project).toLowerCase().includes(q);
    });
    if (!q) {
      freezeOrder(list);
      list = list.slice().sort((a, b) =>
        (order.has(a.id) ? order.get(a.id) : Infinity) -
        (order.has(b.id) ? order.get(b.id) : Infinity));
    }
    rows.replaceChildren();
    for (const g of chatGroups(list, cur)) {
      if (g.head) rows.append(el("div", "cdday", g.head));
      for (const c of g.rows) rows.append(chatOption(project, c, cur, done));
    }
    if (!list.length) {
      // Пустому списку словами отвечает сервер, чем бы ни было поле поиска:
      // «ничего не нашлось» имеет смысл, только когда искали среди чего-то.
      // Пустой архив это свой случай: разговоры есть, просто убранных среди них
      // нет, и молчать об этом значит показывать пустоту без причины.
      let said = st.note || "чатов тут нет";
      if (st.chats.length && q) {
        said = "по запросу ничего не нашлось";
      } else if (st.chats.length && chatArchMode() === "only") {
        said = "в архиве пусто";
      } else if (st.chats.length && !q) {
        // Загруженный набор есть, а показать нечего: положение кнопки спрятало
        // его целиком, например единственный разговор задачи убран в архив.
        // Молчать тут значит читаться как «такого разговора нет», хотя он есть
        // и находится поиском или другим положением кнопки.
        const hidden = st.chats.filter((c) =>
          chatArchMode() === "only" ? !c.archived : c.archived).length;
        if (hidden) {
          const noun = plural(hidden, "разговор", "разговора", "разговоров");
          const verb = hidden === 1 ? "скрыт" : "скрыты";
          said = hidden + " " + noun + " " + verb + " кнопкой архива, ищите запросом";
        }
      }
      rows.append(el("div", "hint", said));
    }
    if (loading) rows.append(el("div", "hint", "ищем по всей машине..."));
    // Перечитка этого открытия ещё в полёте: строка под строками говорит о
    // ней, пока ответ не приехал.
    if (rewarm) rows.append(el("div", "hint", "список перечитывается..."));
    // Окно снимается кнопкой в конце списка: следующая ступень догружается
    // тем же запросом, что и весь список. За поиском кнопки нет вовсе, там
    // список и так приехал целиком.
    // Кнопка стоит, пока окно вообще есть: со снятым окном (days=0) глубже
    // потолка ручки список не достаёт, и кнопке было бы нечего догружать.
    if (!q && st.older && st.days && !loading) {
      const more = el("button", "cdmore", "показать раньше");
      more.addEventListener("click", () => {
        if (loading) return;
        loading = true;
        draw();
        chatLoadWindow(project, st, chatMoreDays(st.days)).then(() => {
          loading = false;
          draw();
        });
      });
      rows.append(more);
    }
  };
  // Список живёт в памяти вкладки, а разговоры родятся и закрываются мимо неё:
  // свой новый чат заводится тут же в панели, соседний в другой вкладке или с
  // телефона, а заголовок дописывает фоновая работа. Прежде перечень читался
  // один раз при сборке панели, и возврат в открытый разговор брал её из пула
  // готовой, поэтому нового чата в списке не было до перезагрузки страницы
  // (жалоба пользователя с шагами). Теперь каждое открытие спрашивает список
  // заново, тем же окном, каким он был прочитан.
  const refresh = () => {
    if (fresh) return;
    fresh = true;
    rewarm = true;
    chatLoadWindow(project, st, st.days).then((ok) => {
      fresh = false;
      rewarm = false;
      // Рисуется только свой список: пока ответ ехал, человек мог закрыть его
      // или открыть заново, и чужой узел трогать нечем.
      if (ok && chatDrop === box) draw();
    }).catch((e) => { fresh = false; rewarm = false; console.error(e); });
  };
  // Строка закрыта или убрана в архив: список перерисовывается сразу, не
  // дожидаясь ответа, а свежий перечень подтверждает это следом. Закрытие
  // (kind "dropped") стирает запись насовсем, уборка ("archived"/"restored")
  // держит её на месте гашёной до следующего открытия. Убрали в архив тот
  // самый разговор, что открыт в панели, значит панель уходит на следующий:
  // второй заход в список для этого не нужен (развилка автора DK-656).
  function done(id, kind) {
    if (kind === "dropped") {
      if (id) st.chats = st.chats.filter((c) => c.id !== id);
    } else if (id && (kind === "archived" || kind === "restored")) {
      justToggled.set(id, kind === "archived");
    }
    if ((kind === "archived" && id === st.sid) || (kind === "dropped" && id === st.blank)) {
      switchChat(chatPanelNext(project, st, id));
    }
    refresh();
    draw();
  }
  find.addEventListener("input", () => {
    // Поиск общий по всей машине и окна не знает: набрали запрос, значит
    // список догружается целиком, и дальше ищется по всему, что есть на
    // машине. Один заход за панель: догруженное остаётся в состоянии.
    if (find.value.trim() && st.days && !loading) {
      loading = true;
      chatLoadWindow(project, st, 0, true).then(() => {
        loading = false;
        draw();
      });
    }
    draw();
  });
  arch.addEventListener("click", (ev) => {
    ev.stopPropagation();
    chatArchSet(chatArchNext(chatArchMode()));
    // Смена положения это другой список не хуже нового открытия: три набора
    // должны остаться настоящими три (положения кнопки задача DK-656 не
    // трогает), а не подмешанным прежним замером.
    order = null;
    justToggled.clear();
    draw();
  });
  kindBtn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    chatKindSet(chatKindNext(chatKindMode()));
    // Смена вида это другой набор строк, и замер порядка начинается заново:
    // подмешанный прежний замер переставлял бы соседей на первом же клике.
    order = null;
    draw();
  });
  draw();
  top.append(find, kindBtn, arch);
  box.append(top, rows);
  anchor.append(box);
  chatDropSet(box);
  if (!again) refresh();
  // Курсор в поле поиска ставится только там, где клавиатуре есть где встать.
  // На телефоне она выезжает на пол-экрана раньше, чем человек успел взглянуть
  // на список, и первым делом её приходится убирать («фокус сразу попадает на
  // поле поиска и выезжает клавиатура», замечание пользователя). Порог тот же,
  // каким отличается весь мобильный вид.
  if (!narrowScreen()) find.focus();
}

// Шапка окна: выбор диалога, «+», модель, переключатель фильтра и крестик.
// chatModelName подписывает выбор квотой: повтор имени у двух подписок
// различим только ею, и подпись стоит в самом тексте строки, а не отдельной
// меткой рядом: метка выглядела кнопкой и путала, текст строкой кнопкой не
// выглядит (DK-1281, отвергнутая метка прежде DK-1177).
function chatModelName(model, harness) {
  return harness ? model + " (" + harness + ")" : model;
}

// Больше входов в разговор нигде нет: с экрана задачи окно открывает тот же
// значок в шапке дашборда.
// Выбор модели стоит в строке отправки, слева от кнопки продолжения: меняют
// модель перед репликой, а не перед чтением ленты, и тянуться за ней в шапку
// было незачем (замечание 8 четырнадцатого круга POC). Ключ выбора двухчастный
// «модель+подписка», и квота названа текстом самой строки: имя одно у двух
// подписок, и без квоты выбор неразличим (DK-1281). Ярус остался в подсказке.
function modelPick(project, st, draftAddr = () => st.addr) {
  const model = el("select", "cdsel");
  model.setAttribute("aria-label", "Модель агента");
  const live = st.entry ? st.entry.liveModel : "";
  // Сохранённый выбор записи хранит пару; пустая подписка в нём это старая
  // запись, и разговор на ней поднимается подпиской-владельцем по порядку
  // харнесов, как прежде.
  const cur = st.entry && st.entry.model
    ? { model: st.entry.model, harness: st.entry.pickHarness || "" }
    : chatModelPref(st.models);
  const isLive = Boolean(st.entry && st.entry.state === "live");
  // Чужую живую сессию выбором с дашборда не переубедить: её клиент уже
  // поднят, и модель у него своя до самого резюма.
  const alien = Boolean(isLive && !st.entry.own && !st.entry.protocol);
  // Живая сессия показывается своей настоящей моделью: молча показывать выбор
  // поверх работающей модели значило бы врать (замечание пользователя: выбран
  // opus, работает fable). Своя живая сессия называет модель записью подъёма,
  // а не транскриптом, поэтому смена видна в списке сразу же. Подписка живого
  // разговора это подписка его транскрипта: чьей квотой он идёт сейчас.
  const shown = isLive && live
    ? { model: live, harness: st.entry.harness || "" }
    : cur;
  // Лестница приезжает от agentctl: имя модели, ярус и подписка, чьей квотой
  // она платится. Своего перечня имён у панели нет, иначе новая подписка на
  // машине не появилась бы тут вовсе.
  const same = (m, pick) => m.model === pick.model && (m.harness || "") === (pick.harness || "");
  const workProtocol = st.entry?.taskRun && st.entry.protocol;
  const opts = (st.models || []).map((m) => {
    if (workProtocol && (m.harness !== st.entry.harness || m.protocol !== workProtocol)) {
      return { ...m, disabled: true };
    }
    return m;
  });
  for (const pick of [cur, shown]) {
    if (!pick.model || opts.some((m) => same(m, pick))) continue;
    // Строка без квоты приезжает только для имени, которого в лестнице нет:
    // рядом с подписанной строкой того же имени голая строка плодит два ряда
    // про одну квоту, и человек снова гадает, чем платится разговор
    // (замечание 1 ревью DK-1281).
    if (!pick.harness && opts.some((m) => m.model === pick.model)) continue;
    opts.unshift({ model: pick.model, tier: "", harness: pick.harness || "", disabled: true });
  }
  // Выбор без подписки ложится на первую строку своего имени: владелец по
  // порядку харнессов у безымянного подъёма и у этой строки один.
  let chosen = opts.findIndex((m) => same(m, shown));
  if (chosen < 0 && shown.model && !shown.harness) {
    chosen = opts.findIndex((m) => m.model === shown.model);
  }
  let selected = opts[chosen] || shown;
  let accepted = 0;
  for (const [i, m] of opts.entries()) {
    const o = el("option", "", chatModelName(m.model, m.harness));
    o.value = m.model;
    // Пара едет атрибутами выбранной опции: имя одно у двух подписок, и
    // одного value на различие не хватает.
    o.dataset.model = m.model;
    o.dataset.harness = m.harness || "";
    o.disabled = Boolean(m.disabled);
    if (m.tier) o.title = m.tier + ", " + m.harness;
    if (i === chosen) o.selected = true;
    model.append(o);
  }
  // Пустая лестница видна там, где человек её и ищет: он открывает список и
  // находит в нём одну строку. Строкой же и сказано, что выбора нет, а причина
  // стоит подсказкой на самом списке.
  if (!(st.models || []).length) {
    const none = el("option", "", "выбора нет: лестница моделей не приехала");
    none.value = "";
    none.disabled = true;
    model.append(none);
  }
  const why = (st.models || []).find((m) => same(m, shown)) ||
    (st.models || []).find((m) => m.model === shown.model);
  // У моделей сверх лестницы яруса нет, и слово «ярус» с пустым значением в
  // подсказку не едет.
  model.title = why
    ? (why.tier
      ? shown.model + ": ярус " + why.tier + ", подписка " + why.harness
      : shown.model + ": сверх лестницы, подписка " + why.harness)
    : (st.modelsNote || "Модель агента");
  // Между подписками tmux сервер переносит транскрипт и сайдкары для резюма
  // (DK-1455). Управляемый Codex применяет модель на следующем ходе своей нити.
  if (alien) {
    model.disabled = true;
    model.title = "Модель выбрана в самом vscode: с дашборда она сменится только на резюме этого чата.";
  }
  const box = el("div", "cmodel cselwrap");
  const menu = el("div", "menu");
  menu.hidden = true;
  const armKey = () => st.task || draftAddr();
  const showOnSelect = (pick) => {
    for (const o of model.children) {
      if (o.tagName !== "OPTION") continue;
      if (o.dataset.model === pick.model && (o.dataset.harness || "") === (pick.harness || "")) {
        o.selected = true;
        return;
      }
    }
  };
  const acceptPick = (pick) => {
    selected = pick;
    showOnSelect(pick);
    pickMenu.setModel(pick);
  };
  const applyPick = (pick) => {
    if (same(pick, selected)) return;
    const revision = chatModelNextRevision();
    // Про удачную смену карточка не всплывает: выбранное имя стоит в самом
    // списке, а у заведённого разговора про смену говорит разделитель ленты.
    // Карточка поверх экрана повторяла это третий раз (замечание
    // пользователя). Отказ карточкой остаётся: он ничем больше не виден.
    if (!st.sid) {
      acceptPick(pick);
      chatModelSet(pick.model, pick.harness, revision);
      if (st.blank) {
        chatModelKeep(project, st.blank, pick.model, pick.harness);
        // Выбранная пара нужна тут же и подъёму: он читает выбор из записи
        // панели, а перерисовка приедет позже реплики.
        if (st.entry) {
          st.entry.model = pick.model;
          st.entry.pickHarness = pick.harness;
        }
      }
      return;
    }
    showOnSelect(selected);
    modelSwitch(project, st, pick, isLive && !alien, revision).then((saved) => {
      if (saved && revision > accepted) {
        accepted = revision;
        acceptPick(pick);
      }
    }).catch(console.error);
  };
  // Мини-полоска глубины в самом поле подписки (DK-1570, макет показа уровня):
  // ручной уровень виден без открытия меню. Без ручного выбора полоски нет,
  // следующий запуск едет вердиктом, и показывать нечего.
  const mbar = el("span", "mbar");
  mbar.hidden = true;
  const mbarPaint = () => {
    const lv = chatEffortOf(project, armKey());
    mbar.hidden = !lv;
    if (!lv) return;
    mbar.replaceChildren(el("i", "mbar-dot"), lv);
    mbar.dataset.level = lv;
    withTip(mbar, "Глубина размышления следующего запуска: " + lv + ".");
  };
  mbarPaint();
  box.append(menu, model, mbar);
  // Меню модели и глубины (DK-1570). Состав тот же, что у стрелки кнопки
  // пуска, и выбирает разговор ровно то же меню. Строка называет подписку с
  // моделью и ярусом, ползунок глубину на один запуск.
  const pickMenu = runPickBody(menu, {
    ladder: opts.filter((m) => !m.disabled),
    emptyNote: workProtocol ? "В исходной подписке нет доступных моделей" : "",
    now: opts[chosen] || null,
    onModel: (m) => applyPick({ model: m.model, harness: m.harness || "" }),
    getEffort: () => chatEffortOf(project, armKey()),
    onEffort: (lv) => {
      chatEffortSet(project, armKey(), lv);
      mbarPaint();
    },
  });
  model.addEventListener("change", () => {
    // Запертый список это текст, а не действие: у чужого окна менять отсюда
    // нечего, и молча писать выбор в память диалога значило бы обещать
    // смену, которой не будет.
    if (model.disabled || model.selectedOptions[0]?.disabled) return;
    const sel = model.selectedOptions[0];
    applyPick({
      model: sel && sel.dataset.model ? sel.dataset.model : model.value,
      harness: sel && sel.dataset.harness ? sel.dataset.harness : "",
    });
  });
  // Клик по выбору модели открывает общее меню, а не нативный список. Меню
  // стоит на общем учёте всплывашек, и клик мимо или Escape закрывает его теми
  // же путями, что и остальные списки панели.
  let held = null;
  const shut = () => { menu.hidden = true; held = null; };
  model.addEventListener("mousedown", (ev) => {
    if (model.disabled) return;
    ev.preventDefault();
    if (!menu.hidden) {
      popupDrop(held);
      shut();
      return;
    }
    popupsShut(null);
    menu.hidden = false;
    // Меню открывается на mousedown, а следующий click приходит по select.
    // Поле и меню входят в один контейнер, иначе этот click закрывает меню.
    held = popupHold(box, shut);
    popFit(model, menu);
    model.focus();
    // Кольцо вердикта спрашивается открытием меню, ведь вердикт зависит от
    // строки задачи, а не от разговора. У разговора без задачи кольца нет.
    if (st.task) armPickRing(project, st.task, pickMenu);
  });
  return box;
}

// modelSwitch меняет модель диалога прямо выбором в списке, без единого
// подтверждения: человек уже сказал, чего хочет, а плашка «перезапустить?»
// была вторым нажатием на ту же мысль (замечание пользователя). Выбор
// записывается в память диалога. Разговор в tmux снимается и поднимается
// резюмом новой моделью: его модель задана запуском процесса. Дорога
// app-server передаёт новую модель следующим turn/start в прежней нити,
// сохраняя текущий ход. Мёртвому разговору хватает записи до резюма.
//
// Удача идёт молча: про смену говорит разделитель в ленте («модель изменена:
// fable -> opus»), его пишет в журнал разговора сама ручка модели, и карточка
// поверх экрана говорила то же самое вторым голосом. Отказ карточкой остаётся:
// разделителя на него не будет, и без карточки человек читал бы ленту старой
// модели, думая, что сменил её.
async function modelSwitch(project, st, pick, live, revision) {
  const at = chatsURL(project) + "/" + encodeURIComponent(st.sid);
  const set = await api(at + "/model", { method: "POST", body: { model: pick.model, harness: pick.harness } });
  if (!set.ok) {
    sayResult(apiSaid(set), true);
    await repaintChat();
    return false;
  }
  chatModelSet(pick.model, pick.harness, revision);
  if (!live || (st.entry && st.entry.protocol)) {
    await repaintChat();
    return true;
  }
  const drop = await api(at + "/stop", { method: "POST", body: { drop: true } });
  if (!drop.ok) {
    sayResult(drop.body.error || "сессия не снялась", true);
    await repaintChat();
    return true;
  }
  const r = await api(at + "/say", { method: "POST", body: { text: chatRemodelSay(pick.model) } });
  if (!r.ok) sayResult(apiSaid(r), true);
  if (r.ok && r.body.way === "resume") chatWait(project, r.body.tmux).catch(console.error);
  await repaintChat();
  return true;
}

// Заказ продолжения после смены модели. Своих слов человек тут не говорил, и
// говорить за него нельзя: заказ едет служебной рамкой, которую лента не
// показывает пузырём вовсе. Про саму смену в ленте говорит разделитель, его
// пишет в журнал разговора ручка модели.
function chatRemodelSay(pick) {
  return "<devkit-remodel>Разговор продолжается моделью " + pick +
    ". Продолжай с того места, где остановился.</devkit-remodel>";
}

// Кольцо агентов в шапке разговора (макет пользователя). Пять сегментов это
// фазы конвейера задачи, бегущая поверх них дуга значит «события в транскрипте
// текут», число в середине это агенты в чатах задачи. Всё приезжает одной
// ручкой-агрегатом /pulse: собирать это на клиенте значило бы четыре запроса на
// каждый оборот опроса.
// Состояния пульса словами: те же, что зовёт сервер. Спящим считается и
// молчащий чат, и разговор без единой живой сессии.
const pulseEmptyState = "empty";
const pulseSilentState = "silent";

const RING_NS = "http://www.w3.org/2000/svg";
const RING_R = 15;
const RING_LEN = 2 * Math.PI * RING_R;
// Толщина кольца одна на всё, что по нему рисуется: и деления этапов, и
// бегущая подсветка занятости берут её отсюда.
const RING_W = 3.2;
// Бегущая подсветка занятости идёт по самому кольцу этапов: тем же радиусом и
// той же толщиной, что деления. Тонкой дугой внутри она читалась вторым
// кружком, отдельным прибором рядом с кольцом, а не жизнью этой работы
// (замечание пользователя). Сегменты под ней видны насквозь, за это отвечает
// прозрачность в стилях. Длина отрезка это доля кольца.
const RING_SPIN_PART = 0.14;

function svgEl(tag, cls) {
  const node = document.createElementNS(RING_NS, tag);
  if (cls) node.setAttribute("class", cls);
  return node;
}

function svgAttrs(node, attrs) {
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
  return node;
}

// Давность словами. Секунды тут нужны: разница между «12 с» и «4 мин» и есть
// вся разница между работающим агентом и молчащим, а workAge ниже минуты
// говорит «меньше минуты» и обе склеивает.
function pulseAge(sec, now) {
  if (!sec) return "";
  const d = Math.max(0, Math.floor(now / 1000 - sec));
  if (d < 60) return d + " с";
  if (d < 3600) return Math.floor(d / 60) + " мин";
  return Math.floor(d / 3600) + " ч " + Math.floor((d % 3600) / 60) + " мин";
}

// Строка состояния под названием разговора говорит про сам этот разговор, а не
// про задачу целиком. Кольцо рядом считает задачу и показывает, что ждёт
// соседняя сессия; в словах под названием такое ожидание врало бы, что вопрос
// задан здесь, и человек искал бы в ленте вопрос, которого в ней нет.
function pulseSubject(p) {
  if (!p) return null;
  // Открытого разговора может не быть вовсе (панель стоит на задаче без чатов),
  // и тогда говорить приходится про кольцо целиком. Слова шкалы в обоих случаях
  // одни: шкала считает задачу, а не разговор.
  const it = p.own || { state: p.state, tool: p.tool, about: p.about, sub: p.sub,
    since: p.since };
  return { state: it.state, tool: it.tool, about: it.about, sub: it.sub,
    since: it.since, held: it.held,
    wait: p.own_wait || (p.own ? null : p.wait),
    wait_since: it.wait_since };
}

// Сколько довода хода помещается в строку состояния. Сервер режет его до
// полусотни знаков, и на телефоне этого много: под названием разговора строка
// одна, и длинный довод выдавливал бы из неё всё остальное.
const WHY_MAX = 44;

// Обрезка по длине с многоточием из трёх точек: одним символом многоточие
// писать нельзя (правила символов), а без обрезки длинный довод выдавливает
// из строки состояния всё остальное.
function truncate(text, max) {
  const t = String(text || "");
  return t.length > max ? t.slice(0, max - 3).trimEnd() + "..." : t;
}

// Части строки состояния, каждая своим полем. Имя инструмента и довод хода
// разведены нарочно: склеенные в одно предложение, они читались кашей
// («последний ход SendMessage Кольцо врёт прогрессом: чинить класс» это имя
// инструмента, слипшееся с началом реплики), и человек не понимал, где
// кончается одно и начинается другое.
function pulseParts(p, now) {
  const it = pulseSubject(p);
  if (!it || it.state === "empty") return [{ text: "живых сессий нет" }];
  if (it.state === "waiting") {
    const from = it.wait_since || (it.wait || {}).since;
    const age = pulseAge(from, now);
    return [{ text: "вопрос человеку" }, { text: age ? age + " без ответа" : "" }];
  }
  // Приставка («последний ход») цепляется к первому непустому полю: у записи
  // старого харнеса имени инструмента может не быть вовсе, и приставка тогда
  // пропала бы вместе с ним.
  // Кусок команды с путём в строку не идёт: он занимал её целиком и читался
  // мусором («SC=/private/tmp/...»), а сказать должен был одно, чем агент
  // занят. Смотреть команду целиком есть где, в самой ленте.
  const move = (lead) => {
    const list = [
      { text: it.sub || "", cls: "csub" },
      { text: it.tool || "", cls: "ctool" },
    ];
    const head = list.find((x) => x.text);
    if (head && lead) head.lead = lead;
    return list;
  };
  if (it.state === "silent" || it.state === "idle") {
    // Простой это не тишина в эфире, а сессия без хода: она жива и её можно
    // спросить. Слово выбрано так, чтобы его не читали как вопрос человеку.
    const age = pulseAge(it.since, now);
    return [{ text: "простаивает" + (age ? " " + age : "") }].concat(
      it.tool || it.about ? move("последний ход ") : []);
  }
  const age = pulseAge(it.since, now);
  // Ход, который идёт прямо сейчас, подписан «идёт», а не давностью: у долгой
  // команды в журнале одна запись в начале, и «две минуты назад» читалось бы
  // как «агент замолчал», тогда как он занят ровно этой командой.
  const when = it.held ? "идёт " + age : age + " назад";
  // Прогресса цели тут нет: его несёт кольцо делениями, и второй раз словами
  // он только забивал строку.
  return move("").concat([{ text: age ? when : "" }]);
}

// Те же части одной строкой: подсказка кольца и заголовок окна берут слова,
// а не разметку.
function pulseWords(p, now) {
  return pulseParts(p, now).map((x) => (x.text ? (x.lead || "") + x.text : ""))
    .filter(Boolean).join(" | ");
}

// Чем занят агент строкой списка: работающий назван инструментом и давностью
// хода, ждущий сроком без ответа, простаивающий сроком простоя. Простой и
// ожидание тут разные слова нарочно: у первого никто ничего не спрашивал.
function pulseAgentParts(a, now) {
  if (a.state === "waiting") {
    const age = pulseAge(a.wait_since || a.since, now);
    return [{ text: "ждёт ответа" }, { text: age ? age + " без ответа" : "" }];
  }
  const age = pulseAge(a.since, now);
  if (a.state === "silent" || a.state === "idle") {
    return [{ text: "простаивает" + (age ? " " + age : "") }];
  }
  return [
    { text: a.sub || "", cls: "csub" },
    { text: a.tool || "", cls: "ctool" },
    // Довод хода зовётся cabout, а не cwhy: имя cwhy носит чип с причиной
    // блока, и одно имя на два поля сталкивало их правила ширины.
    { text: truncate(a.about || "", WHY_MAX), cls: "cabout" },
    { text: age ? (a.held ? "идёт " + age : age) : "" },
  ];
}

function pulseAgentWords(a, now) {
  return pulseAgentParts(a, now).map((x) => x.text).filter(Boolean).join(" | ");
}

// С какого момента ждут: человеку нужен не только срок, но и час, с которого
// разговор стоит. Час без даты: ожидание старше суток тут не живёт, его снимает
// страховка сторожка.
function pulseAgentSince(a) {
  if (a.state !== "waiting" || !a.wait_since) return "";
  return "с " + localTime(new Date(a.wait_since * 1000).toISOString());
}

// Деления шкалы: закрашены пройденные, остальные лежат разметкой. Процентов у
// деления нет, оно либо пройдено, либо нет.
//
// Шкала бывает трёх видов, и разница между ними не косметическая. У задачи с
// записью этапов это пять фаз конвейера. У цели конвейер неприменим по смыслу:
// она не проходит код с ревью, а режется на задачи, и её ход это доля закрытых.
// А там, где источник молчит, шкалы нет вовсе: кольцо остаётся индикатором
// состояния, потому что нарисованное деление человек читает как знание о ходе
// работы, которого у дашборда нет.

function ringArc(cls, span, at) {
  const c = svgEl("circle", cls);
  svgAttrs(c, {
    cx: 18, cy: 18, r: RING_R, fill: "none",
    "stroke-width": RING_W, "stroke-linecap": "butt",
    "stroke-dasharray": Math.max(span, 0.01).toFixed(2) + " " + (RING_LEN - span).toFixed(2),
    "stroke-dashoffset": (-at).toFixed(2),
  });
  return c;
}

// Дорожка кольца. Шкалы хода на нём больше нет вовсе: деления задач нарезки и
// фазы конвейера были немой разметкой («что значат девять сегментов и шесть
// зелёных?»), а ход работы показан там, где ему место, блоком «Задачи цели» на
// экране цели и этапом на экране задачи. Кольцо осталось про агентов: сколько
// работает, кто ждёт, каким цветом.
function ringTrack(box) {
  box.append(ringArc("track", RING_LEN, 0));
}

// Сколько пунктов плана кольцо рисует делениями. Длинный план это уже пунктир,
// и вместо него закрашивается доля сделанного.
const RING_MAX_SEGS = 12;
const RING_GAP = 3;

// Сколько закрытых этапов кольцо оставляет на виду. Кольцо показывает текущую
// работу, а не историю сессии: у сессии, которая делегирует третий день,
// этапов набирается под сотню, дольки становятся тоньше волоса и сливаются в
// сплошную полосу (замечание пользователя). В окне остаются все незакрытые
// этапы и последние закрытые, полное число живёт в подсказке.
const RING_DONE_KEEP = 5;

// Окно кольца: незакрытые этапы целиком, закрытые последние. Порядок пунктов
// сохраняется, потому что он и есть ход работы. Если и после этого этапов
// больше, чем кольцо умеет показать дольками, остаются свежие: сплошная дуга
// вместо долек это и есть та полоса, на которую жаловался человек.
function ringWindow(plan) {
  const list = plan || [];
  const done = list.filter((it) => it.state === "completed");
  const skip = Math.max(0, done.length - RING_DONE_KEEP);
  let seen = 0;
  const kept = list.filter((it) => {
    if (it.state !== "completed") return true;
    seen += 1;
    return seen > skip;
  });
  return kept.length > RING_MAX_SEGS ? kept.slice(kept.length - RING_MAX_SEGS) : kept;
}

// Деления кольца это этапы работы сессии: закрашенное сделано, подсвеченное
// идёт, пустое ждёт. Этапов нет, значит делений нет вовсе: ровная дорожка
// честнее выдуманной шкалы. Сюда приходит окно (ringWindow), поэтому долек
// всегда столько, сколько кольцо умеет показать: прежде длинный план рисовался
// одной сплошной дугой с засечкой, и она читалась слипшейся полосой.
function ringPlan(box, plan) {
  const done = plan.filter((it) => it.state === "completed").length;
  // План выполнен целиком: кольцо замыкается одной дугой. Щели между
  // делениями тут читались бы как незакрытые пункты, которых нет.
  if (done === plan.length) {
    box.append(ringArc("seg on", RING_LEN, 0));
    return;
  }
  const step = RING_LEN / plan.length;
  const arc = Math.max(step - RING_GAP, 1);
  plan.forEach((it, i) => {
    const cls = it.state === "completed" ? " on" : it.state === "in_progress" ? " here" : "";
    box.append(ringArc("seg" + cls, arc, i * step));
  });
}

// Имя шаблона для печати: у собранного плана это «шаблон <имя>», а план из
// одних слов агента честно называется «без шаблона».
function planTpl(tpl) {
  if (!tpl) return "";
  return tpl === "без шаблона" ? tpl : "шаблон " + tpl;
}

// Список плана: галочка у сделанного, стрелка у идущего, пусто у ждущего.
// Идущий пункт назван формой «делаю» (activeForm), как его пишет сам агент.
function planList(plan) {
  const box = el("div", "plist");
  for (const it of plan) {
    const row = el("div", "prow2 p-" + (it.state || "pending"));
    row.append(el("span", "pmark", it.state === "completed" ? "+"
      : it.state === "in_progress" ? ">" : ""));
    row.append(el("span", "ptext2",
      it.state === "in_progress" && it.active ? it.active : it.text));
    // Работа субагента помечена: в файле плана сессии такого пункта нет вовсе,
    // он приехал с розданной работы, боковым журналом либо планом самого
    // субагента, и человек, сверяющий кольцо с планом, иначе читает его чужим
    // (живой разбор сессии devkit-2e).
    if (it.src === "sub") {
      row.append(withTip(el("span", "psub", "субагент"),
        "пункт розданной работы: боковой журнал вызова или план самого субагента, а не план сессии"));
    }
    // Этап со следом-словом помечен: деления кольца мерят его тем же числом,
    // а закрывает его слово агента, и читателю кольца стоит это видеть заранее.
    if (it.trace === "слово") {
      row.append(withTip(el("span", "psub", "слово"),
        "этап без машинного следа: закрывается словом агента, а не проверкой"));
    }
    box.append(row);
  }
  return box;
}

// Кольцо целиком. Разметка одна на все четыре состояния, состояние это класс
// обёртки: разводить четыре ветки сборки значило бы держать четыре разметки.
function pulseRing(project, p) {
  // Узел кольца живёт весь заход, а не пересобирается каждым тиком пульса:
  // пересборка снимала открытый по клику список, и он закрывался от любой
  // записи агента в ленте (жалоба пользователя). Данные обновляются на месте.
  const wrap = el("div", "ringwrap");
  const trigger = el("button", "ringbtn");
  trigger.type = "button";
  trigger.setAttribute("aria-expanded", "false");
  const pop = el("div", "pop");
  const box = svgEl("svg", "ring");
  svgAttrs(box, { viewBox: "0 0 36 36", width: 36, height: 36, "aria-hidden": "true" });
  const halo = svgEl("circle", "halo");
  svgAttrs(halo, { cx: 18, cy: 18, r: 17.4, fill: "none", "stroke-width": 1.2 });
  const g = svgEl("g", "");
  g.setAttribute("transform", "rotate(-90 18 18)");
  // Дуга живёт между опросами, чтобы вращение не начиналось каждый раз заново.
  const comet = svgEl("circle", "comet");
  svgAttrs(comet, {
    cx: 18, cy: 18, r: RING_R, fill: "none", "stroke-width": RING_W,
    "stroke-linecap": "round",
    "stroke-dasharray": (RING_LEN * RING_SPIN_PART).toFixed(2) + " " +
      (RING_LEN * (1 - RING_SPIN_PART)).toFixed(2),
  });
  const center = svgEl("g", "");
  box.append(halo, g, comet, center);
  trigger.append(box);
  wrap.append(trigger, pop);
  // Список открывается и закрывается кликом по кольцу, а мимо и Escape его
  // гасит общий учёт всплывашек. Наведением он больше не показывается вовсе:
  // показ по hover держал список открытым поверх снятого класса, и второй
  // клик по кольцу выглядел не работающим (жалоба пользователя).
  let held = null;
  const shut = () => {
    wrap.classList.remove("open");
    trigger.setAttribute("aria-expanded", "false");
    held = null;
  };
  wrap.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (ev.target && ev.target !== wrap && nodeInside(pop, ev.target)) return;
    if (wrap.classList.contains("open")) {
      popupDrop(held);
      shut();
      return;
    }
    popupsShut(null);
    wrap.classList.add("open");
    trigger.setAttribute("aria-expanded", "true");
    held = popupHold(wrap, shut);
  });
  wrap.ringFill = (next) => {
    const open = wrap.classList.contains("open");
    const plan = (next && next.plan) || [];
    // Плана нет и все спят: кольца нет вовсе, вместо него тонкий контур той же
    // кликабельной зоны. Серый бублик обещал бы работу, которой нет, а вход в
    // список агентов нужен и тут.
    // Парковка идёт сюда же: ожидание строки это её состояние, и бублик с
    // числом обещал бы живую работу, которой нет вовсе.
    const asleep = !next || next.state === pulseEmptyState || next.state === pulseSilentState ||
      Boolean(next && next.parked);
    const ghost = !plan.length && asleep;
    wrap.className = "ringwrap r-" + ((next && next.state) || "empty") +
      (next && next.parked ? " parked" : "") +
      (ghost ? " ghost" : "") + (open ? " open" : "");
    // Сегменты и счёт в центре идут по окну: сотня долек за три дня работы
    // сливалась в сплошную полосу и не говорила ни о чём.
    const shown = ringWindow(plan);
    g.replaceChildren();
    if (ghost) g.append(ringArc("ghost", RING_LEN, 0));
    else if (shown.length) ringPlan(g, shown);
    else ringTrack(g);
    // В середине стоят работающие, а у ждущего кольца ждущие. Простаивающие
    // сюда не идут: сложенные с работающими они врали, что работа кипит, тогда
    // как второй разговор задачи стоит без хода второй час.
    // Дробь в середине считается за сессию целиком, а не по окну показа:
    // числитель по окну залипал на пятёрке навсегда (окно держит пять
    // последних закрытых), и продвижения работы по кольцу видно не было
    // (решение пользователя). Окно осталось тем, чем и было, нарезкой
    // сегментов: сотня долек за три дня работы сливалась в сплошную полосу.
    const mid = ringMiddle(next, plan);
    center.replaceChildren();
    if (mid) center.append(mid);
    fillPop(pop, project, next);
    // Подсказка у кольца одна, всплывающим списком: браузерная подсказка поверх
    // него говорила то же самое вторым разом и перекрывала сам список.
    const tip = [ringStages(plan, shown), ringTally(next), pulseWords(next, Date.now()), next && next.parked && next.block]
      .filter(Boolean).join(". ");
    trigger.setAttribute("aria-label", tip);
  };
  wrap.ringFill(p);
  return wrap;
}

// Что стоит в середине кольца: ход работы этапами, «выполнено/всего». Число
// агентов там ничего не говорило человеку («отображение количества агентов
// неинформативно», замечание пользователя): агент один и тот же, а знать надо,
// сколько шагов работы позади. Считается дробь за сессию целиком: по окну
// показа числитель залипал на пятёрке навсегда, потому что окно держит ровно
// пять последних закрытых этапов, и продвижение работы по кольцу было не
// видно. Этапов нет вовсе, значит в середине остаётся прежнее: ждущие у
// ждущего кольца, работающие у работающего.
// Число в середине кольца. Ход по этапам стоит дробью в два яруса: выполнено
// сверху, всего снизу, между ними тонкая черта. В строку («5/7») каждое число
// делило ширину с соседом и с косой чертой, и крупный шрифт задевал дугу, а
// мелкий не читался (решение пользователя). В два яруса каждому числу
// достаётся вся ширина просвета, и шрифт берётся крупнее. Прочие значения
// (ждущие, работающие) это одно число, и ярус у него один. Числа тут бывают
// двузначными с обеих сторон (43/57 у сессии, которая делегирует третий день),
// и просвет кольца под это и мерялся.
function ringNum(num) {
  const parts = String(num).split("/");
  if (parts.length !== 2) {
    const one = svgEl("text", "rnum");
    svgAttrs(one, { x: 18, y: 18, "text-anchor": "middle", "dominant-baseline": "central" });
    one.textContent = num;
    return one;
  }
  // Трёхзначный ярус в просвет кольца тем же кеглем не влезает, а сессии с
  // сотней этапов бывают: такой дроби кегль сбавляется классом, и место ей
  // считает та же вёрстка.
  const wide = Math.max(parts[0].length, parts[1].length) > 2;
  const g = svgEl("g", "rfrac" + (wide ? " rlong" : ""));
  // Ярусы стоят вплотную к черте: просвет кольца это круг радиусом около
  // четырнадцати, и дробь целиком укладывается в его середину.
  const top = svgEl("text", "rnum");
  svgAttrs(top, { x: 18, y: 12.4, "text-anchor": "middle", "dominant-baseline": "central" });
  top.textContent = parts[0];
  const line = svgEl("line", "rbar");
  // Черта чуть шире самого длинного яруса и заметно внутри дуги: этапы считают
  // за сессию целиком, и ярус это одна или две цифры.
  const half = wide ? 7 : (Math.max(parts[0].length, parts[1].length) > 1 ? 6 : 4.5);
  svgAttrs(line, { x1: 18 - half, x2: 18 + half, y1: 18, y2: 18, "stroke-width": 0.9 });
  const low = svgEl("text", "rnum");
  svgAttrs(low, { x: 18, y: 23.6, "text-anchor": "middle", "dominant-baseline": "central" });
  low.textContent = parts[1];
  g.append(top, line, low);
  return g;
}

// list тут это весь план сессии, а не окно показа: дробь считает сессию
// целиком.
function ringNumber(p, list) {
  list = list || [];
  if (list.length) {
    return list.filter((it) => it.state === "completed").length + "/" + list.length;
  }
  if (!p) return "";
  // Ждёт сама строка, а разговоров за ней нет: единица в середине читалась как
  // счёт ждущих агентов, которых нет ни одного. Про блокировку тут говорят
  // слова рядом с кольцом.
  if (p.parked) return "";
  if (p.state === "waiting") return String(p.waiting || 1);
  return p.working > 0 ? String(p.working) : "";
}

// Ракета вместо числа работающих: рисунок собран прямыми линиями, как и
// остальные значки кольца, библиотеки иконок тут нет. Нос, плечи, две дужки
// хвостовых стабилизаторов и вырез между ними, иллюминатор отдельным кругом.
function ringRocket() {
  const g = svgEl("g", "rrocket");
  const body = svgEl("path", "rbody");
  svgAttrs(body, { d: "M18,11 L21,17 L21,22 L24,25 L18,22.5 L12,25 L15,22 L15,17 Z" });
  const win = svgEl("circle", "rwin");
  svgAttrs(win, { cx: 18, cy: 16, r: 1.3 });
  g.append(body, win);
  return g;
}

// Середина кольца: дробь плана, число работающих или, если своего плана у
// живой работы нет вовсе, ракета (DK-978). Дашборд меток сторожа plan-watch
// не читает, тут хватает того, что план пуст у сессии, которая прямо сейчас
// работает: человек читает ракету как быстрое действие на один ход, а не как
// вставшую сессию.
function ringMiddle(p, list) {
  list = list || [];
  if (!list.length && p && !p.parked && p.state === "working" && p.working > 0) {
    return ringRocket();
  }
  const num = ringNumber(p, list);
  return num ? ringNum(num) : null;
}

// Этапы словами для подсказки: сколько их за сессию и сколько из них видно
// сегментами. Дробь в середине говорит про сессию целиком, а дольками кольцо
// показывает только окно, и без этих слов человек считал бы дольки, не сходясь
// с дробью.
function ringStages(plan, shown) {
  const list = plan || [];
  const all = list.length;
  if (!all) return "";
  const done = list.filter((it) => it.state === "completed").length;
  const said = "этапов за сессию " + done + " из " + all;
  const seen = (shown || []).length;
  return seen && seen < all ? said + ", сегментами видно " + seen + " последних" : said;
}

// Подпись кольца: сколько кого. Число в середине говорит про работающих, и без
// подписи человек не узнал бы, что рядом стоит второй разговор той же задачи.
function ringTally(p) {
  if (!p || !p.count) return "живых сессий нет";
  const bits = [];
  if (p.working) bits.push(p.working + " " + plural(p.working, "работает", "работают", "работают"));
  if (p.waiting) bits.push(p.waiting + " " + plural(p.waiting, "ждёт ответа", "ждут ответа", "ждут ответа"));
  if (p.idle) bits.push(p.idle + " " + plural(p.idle, "простаивает", "простаивают", "простаивают"));
  return bits.join(", ") || p.count + " " + plural(p.count, "разговор", "разговора", "разговоров");
}

// Всплывающий список агентов задачи. Строка ведёт в свой разговор: кольцо тут
// не только показывает, но и есть дорога до того, кто ждёт.
function ringPop(project, p) {
  const pop = el("div", "pop");
  fillPop(pop, project, p);
  return pop;
}

// Содержимое списка на месте: сам узел поповера живёт весь заход, иначе
// открытый список закрывался бы каждым тиком пульса.
function fillPop(pop, project, p) {
  pop.replaceChildren();
  // План сессии стоит первым: деления кольца это он, и без списка они немые.
  const plan = (p && p.plan) || [];
  if (plan.length) {
    const tpl = planTpl(p && p.plan_template);
    if (tpl) pop.append(el("div", "prow pempty", tpl));
    pop.append(planList(plan));
  } else {
    pop.append(el("div", "prow pempty", "Плана пока нет"));
  }
  if (p && p.parked && p.block) pop.append(el("div", "prow pempty pwhy", p.block));
  const list = (p && p.agents) || [];
  const now = Date.now();
  if (!list.length) {
    pop.append(el("div", "prow pempty", "живых сессий нет"));
    return;
  }
  for (const a of list) {
    const row = el("div", "prow" + (a.own ? " own" : ""));
    row.append(el("span", "pdot p-" + a.state));
    const who = el("div", "pwho");
    const name = el("div", "pname");
    name.append(el("b", "", a.name));
    // Пометка открытого разговора стоит отдельным словом, а не приписью к
    // имени: приписанная, она резалась вместе с ним и пропадала первой.
    if (a.own) name.append(el("span", "pown", "открыт"));
    who.append(name);
    // Предмет разговора второй строкой: два чата одной задачи различаются
    // только им, и без него человек спрашивает, откуда в кольце второй агент.
    if (a.title) who.append(el("span", "ptitle", a.title));
    // Занятие идёт третьей строкой, а не колонкой справа: в двух колонках
    // моноширинная команда и имя захода отнимали ширину друг у друга, и
    // резались оба.
    const what = el("div", "pwhat");
    for (const part of pulseAgentParts(a, now)) {
      if (!part.text) continue;
      if (what.children.length) what.append(el("span", "csep", "|"));
      what.append(el("span", part.cls || "", part.text));
    }
    const from = pulseAgentSince(a);
    if (from) what.append(el("span", "pfrom", " " + from));
    who.append(what);
    row.append(who);
    row.addEventListener("click", (ev) => {
      ev.stopPropagation();
      switchChat(a.session);
    });
    pop.append(row);
  }
}

// Пульс опрашивается сам: шапка панели собирается один раз на открытие
// разговора, и перерисовка экрана её не трогает, поэтому кольцо ходит за своей
// ручкой по таймеру и меняет только себя.
const PULSE_POLL = pollRate("pulse", 5000);

// Ручка спрашивается и про задачу, и про открытый разговор разом: кольцо
// считает задачу целиком, а слова под названием отвечают за тот чат, который
// человек видит, и собирать их двумя заходами незачем.
function pulseURL(project, st) {
  const q = [];
  if (st.task) q.push("task=" + encodeURIComponent(st.task));
  if (st.sid) q.push("sid=" + encodeURIComponent(st.sid));
  return "/api/projects/" + encodeURIComponent(project) + "/pulse?" + q.join("&");
}

function wireRing(project, st, slot) {
  const put = (p) => {
    // Узел кольца переживает тик: пересборка снимала бы открытый список.
    const has = slot.children && slot.children[0];
    if (has && has.ringFill) has.ringFill(p);
    else slot.replaceChildren(pulseRing(project, p));
  };
  const load = async () => {
    const r = await api(pulseURL(project, st));
    if (r.ok) put(r.body);
  };
  load().catch(console.error);
  chatLive.push(pollEvery(PULSE_POLL, load));
}

// Привязка разговора к задаче рукой. Дашборд узнаёт задачу сессии по реестру
// чатов, по первой реплике и по имени бокового дерева, и все три способа мимо,
// когда человек поднял клиента сам: чат чужой подписки к задаче не привяжется
// никогда, и в ленте задачи его не будет. Ручка привязки есть (DK-431), а
// вызова с экрана после переделки POC не осталось вовсе.
//
// Меню говорит про то, что тут делают, и больше ни про что. У разговора без
// задачи это привязка, у привязанного смена и снятие, и каждое названо своей
// кнопкой. Абзаца про реестр чатов и про снятие пустым значением тут нет
// нарочно: механику меню не пересказывает, а снятие делает кнопка, а не
// догадка про пустое поле (замечание пользователя).
function chatBindOpen(project, st, line) {
  chatDropShut();
  const menu = el("div", "cdrop cdbind");
  menu.append(el("div", "dwhy", st.task ? "Привязка к " + st.task : "Укажите задачу для привязки"));
  const field = el("input", "cbindin");
  field.type = "text";
  field.value = st.task || "";
  field.placeholder = "например, " + (st.task || "DK-123");
  field.setAttribute("aria-label", "номер задачи");
  menu.append(field);
  const send = (task) => {
    chatDropShut();
    bindSession(project, st.sid, task).catch(console.error);
  };
  const go = el("button", "btn btn-sm btn-acc", st.task ? "Сменить" : "Привязать");
  go.addEventListener("click", (ev) => {
    ev.stopPropagation();
    send(field.value.trim().toUpperCase());
  });
  menu.append(go);
  if (st.task) {
    const off = el("button", "btn btn-sm", "Снять привязку");
    off.addEventListener("click", (ev) => { ev.stopPropagation(); send(""); });
    menu.append(off);
  }
  menu.addEventListener("click", (ev) => { ev.stopPropagation(); });
  line.append(menu);
  chatDropSet(menu);
}

function chatHead(project, st) {
  const head = el("div", "chead");
  const line = el("div", "chline");

  const pick = el("button", "cdpick");
  // Номер задачи стоит лейблом при названии диалога, а не отдельной кнопкой
  // «Экран DK-397» под шапкой: место экономится, а нажатие ведёт туда же
  // (замечание 17).
  if (st.task) {
    const lab = withFull(el("span", "cdtask", st.task), st.title ? st.task + ": " + st.title : st.task);
    lab.addEventListener("click", (ev) => {
      ev.stopPropagation();
      goFromChat(project + "/" + st.task);
    });
    pick.append(lab);
  }
  // Переход между целью и её задачами это навигация по записям, а не перенос
  // назначения (LLD DK-1422, решение 6): чип называет другую сторону связи и
  // открывает основной чат той записи на той же доске. Встречный переход от
  // цели к задачам чипами не строится: шапка называет одну запись, состав
  // задач цели виден на её экране (DK-1484, инвариант поверхности чата).
  if (st.main && st.main.goal && st.main.goal !== st.task) {
    const lab = withFull(el("span", "cdtask", "цель " + st.main.goal),
      "основной чат цели " + st.main.goal);
    lab.addEventListener("click", (ev) => {
      ev.stopPropagation();
      openChat(st.main.goal);
    });
    pick.append(lab);
  }
  // У каждого состояния панели своё имя, «чата нет» не говорит ни одно: у
  // нового чата диалога ещё нет по замыслу, протухший адрес назван находкой
  // честно, старый разговор глубже видимого списка подписан своим ID, а пустой
  // проект говорит про пустоту, не про поломку (замечания пользователя).
  const picked = st.lift ? "Сессия поднимается"
    : st.fresh ? "Новый чат"
    : st.lost ? "Чат не найден"
    : st.entry ? chatTitle(st.entry)
    : st.sid ? "чат " + st.sid.slice(0, 8)
    // Панель, открытая по задаче, называется задачей. «Чатов пока нет» тут
    // стояло парой с такой же строкой в ленте, и человек читал два сообщения о
    // пустоте подряд там, где панель уже открыта (замечание пользователя).
    : st.task ? "задача " + st.task
    : "Чатов пока нет";
  pick.append(withFull(el("b", "", picked), picked));
  const car = el("span", "cdcar");
  car.append(icon("i-caret"));
  pick.append(car);
  pick.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (chatDrop) {
      chatDropShut();
      return;
    }
    chatDropOpen(project, st, line);
  });
  line.append(pick);

  const add = el("button", "cdbtn");
  add.append(icon("i-plus"));
  add.title = "Новый чат";
  add.setAttribute("aria-label", "Новый чат");
  add.addEventListener("click", (ev) => {
    ev.stopPropagation();
    // Из контекста задачи новый чат бывает двух видов: про задачу (агент
    // получит её контекст хуком старта) и свободный, ни к чему не привязанный
    // (замечание 13). Без задачи выбирать не из чего, и меню не открывается.
    // Спрашивают тут разговор, а не панель: у панели задача своя, ею же
    // фильтруется список, и разговору, привязанному чужой доской, она пуста.
    const made = chatMakeTask(st);
    if (!made) {
      chatBlankMake(project, "", st).catch(console.error);
      return;
    }
    chatDropShut();
    const menu = el("div", "cdrop cdmenu");
    for (const [label, id] of [
      ["Чат задачи " + made, made],
      ["Произвольный чат", ""],
    ]) {
      const opt = el("div", "cdrow", label);
      opt.addEventListener("click", () => { chatDropShut(); chatBlankMake(project, id, st).catch(console.error); });
      menu.append(opt);
    }
    line.append(menu);
    chatDropSet(menu);
  });
  line.append(add);

  // Привязка к задаче стоит рядом с заведением нового чата: обе про то, чей
  // это разговор. У пустого адреса привязывать нечего, сессии ещё нет.
  //
  // Кнопка называет то, чего не хватает. У свободного чата это привязка, и
  // кнопка подсвечена. У привязанного привязка уже сделана и видна чипом
  // задачи, поэтому предлагать её второй раз нечем: кнопка тут говорит про
  // смену и снятие, а слова «привязать к задаче» из неё ушли (замечание
  // пользователя по снимку).
  if (st.sid) {
    const bind = el("button", "cdbtn" + (st.task ? "" : " warn"));
    bind.append(icon("i-in"));
    // Чем узнана задача разговора, говорит сервер (bindTask): «задача не с
    // доски проекта», «свободный чат», «говорит о XR-1». Раньше это стояло
    // плашкой под заголовком, а плашка занимала строку под то, что и так
    // сказано значком (замечание пользователя).
    const said = (st.entry && st.entry.note) ? " (" + st.entry.note + ")" : "";
    bind.title = st.task ? "Привязка к " + st.task + said + ": сменить или снять"
      : "Свободный чат" + said + ": привязать к задаче рукой";
    bind.setAttribute("aria-label", bind.title);
    bind.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (chatDrop) {
        chatDropShut();
        return;
      }
      chatBindOpen(project, st, line);
    });
    line.append(bind);
  }

  // Переключатель фильтра стоит справа и виден только там, где есть что
  // фильтровать: без задачи в адресе фильтровать нечем, и погашенная кнопка
  // там обещала бы несуществующее действие.
  if (st.task) {
    const filt = el("button", "cdbtn" + (chatFilterOn() ? " on" : ""));
    filt.append(icon("i-filter"));
    filt.title = chatFilterOn()
      ? "Список отфильтрован по " + st.task + ": нажмите, чтобы видеть все чаты"
      : "Список показывает все чаты: нажмите, чтобы оставить только " + st.task;
    filt.setAttribute("aria-label", filt.title);
    // Тумблер правит только состав выпадающего списка, а не экран: прежде он
    // звал общую перерисовку, и от переключения фильтра пересобирались панель
    // с лентой, хотя видимое содержимое то же самое (жалоба пользователя).
    const paintFilt = () => {
      filt.className = "cdbtn" + (chatFilterOn() ? " on" : "");
      filt.title = chatFilterOn()
        ? "Список отфильтрован по " + st.task + ": нажмите, чтобы видеть все чаты"
        : "Список показывает все чаты: нажмите, чтобы оставить только " + st.task;
      filt.setAttribute("aria-label", filt.title);
    };
    filt.addEventListener("click", (ev) => {
      ev.stopPropagation();
      chatFilterSet(!chatFilterOn());
      paintFilt();
      // Открытый список пересобирается на месте: он и есть всё, что меняет
      // фильтр. Закрытый соберётся с новым фильтром сам, когда его откроют.
      if (chatDrop) chatDropOpen(project, st, line, true);
    });
    line.append(filt);
  }

  const shut = el("button", "nx");
  shut.setAttribute("aria-label", "Закрыть панель");
  shut.title = "Закрыть панель";
  shut.append(icon("close"));
  shut.addEventListener("click", () => { chatDropShut(); closeChat(); });
  line.append(shut);
  // Кольцо агентов стоит слева от названия разговора, а не в строке доски:
  // человек смотрит в панель, когда разговаривает, и состояние захода нужно
  // ему тут же. Название с подписью уезжают в колонку справа от кольца.
  const ct = el("div", "ct");
  ct.append(line);
  const slot = el("div", "rslot" + (st.entry?.protocol ? " app-ring" : ""));
  head.ringWorking = (working) => slot.classList.toggle("working", working);
  head.append(slot, ct);

  // Плашки под заголовком нет вовсе: подпись привязки уехала подсказкой на
  // значок привязки, метаданные разговора на его название, а состояние читается
  // кольцом и самой лентой. Строка под заголовком повторяла соседей и занимала
  // место, которого в шапке нет (замечание пользователя).
  if (st.entry) {
    const bits = [chatWhen(st.entry)];
    if ((st.entry.tasks || []).length) bits.push(st.entry.tasks.join(", "));
    if (st.entry.tree) bits.push(st.entry.tree);
    if (st.entry.tmux) bits.push("tmux " + st.entry.tmux);
    const tip = bits.filter(Boolean).join(", ");
    if (tip) {
      pick.title = tip;
      pick.setAttribute("aria-label", chatTitle(st.entry) + ": " + tip);
    }
  }
  wireRing(project, st, slot);
  // Шапка отдаёт переподъём кольца наружу, как панель отдаёт свой: слот пула
  // позовёт его при возврате в разговор.
  chatRingArm = () => wireRing(project, st, slot);
  return head;
}

// Блок плана на экране задачи. План берётся тем же пульсом, что кормит кольцо
// в шапке разговора: он уже знает ведущую живую сессию задачи, и второго
// разбора транскрипта тут не нужно. Пока плана нет, блока на экране нет.
function wireTaskPlan(project, id, page) {
  const card = pane("План агента", "");
  card.card.classList.add("tplan");
  card.card.hidden = true;
  page.append(card.card);
  const put = (p) => {
    const plan = (p && p.plan) || [];
    card.card.hidden = !plan.length;
    if (!plan.length) return;
    const who = (p.own && p.own.name) || (p.agents || []).map((a) => a.name)[0] || "";
    card.sub.textContent = [planTpl(p.plan_template), who ? "сессия " + who : ""]
      .filter(Boolean).join(", ");
    card.body.replaceChildren(planList(plan));
  };
  const load = async () => {
    const r = await api("/api/projects/" + encodeURIComponent(project) +
      "/pulse?task=" + encodeURIComponent(id));
    if (r.ok) put(r.body);
  };
  load().catch(console.error);
  agentLive.push(pollEvery(PULSE_POLL, load));
}

// Прерывать ход можно у своей работающей tmux-сессии: занятость приходит
// записью реестра (idle), а принадлежность именем tmux. Окно vscode это чужой
// процесс, мёртвая сессия ход не ведёт вовсе.
function chatStoppable(st) {
  const e = st && st.entry;
  return Boolean(e && e.state === "live" && e.tmux && !e.idle);
}

// Кнопки строки, чью работу ведёт наша сессия: разговор и продолжение. Стопа
// тут нет: снимать нечего, tmux-сессии дашборда у такой работы не бывает.
// Вход в разговор задачи прямо со строки. Стоит у каждой строки доски, чем бы
// она ни была занята: чат к конвейеру не привязан, у задачи без сессии он
// поднимет новый разговор, а у чужой работы разговор идёт у нас и её не
// трогает. Правило от этого объясняется одной фразой, «чат есть у каждой
// задачи», и человеку не приходится гадать, где кнопка есть, а где нет
// (замечание пользователя).
//
// Подпись у кнопки значком, а не словом: рядом стоит «Продолжить», и два
// слова подряд слипались в кашу.
// Ожидание ответа кнопка чата не помечает вовсе: признак живёт чипом у самой
// строки (waitChip), и кружок на кнопке дублировал его, вися рядом криво
// (замечание пользователя). Кнопка отвечает за одно, вход в разговор.
// works приезжают тем же обходом, что нарисовал строку: у строки доски это
// работы её проекта, у записи накопителя их нет вовсе, и тогда признак берётся
// у последнего обхода экрана.
// Кнопка разговора одна на все три раздела: тот же значок той же величины, та
// же подсказка по наведению, тот же класс. Строка сессии строила её своим
// куском кода, и значок чата у неё жил своей жизнью (замечание пользователя про
// разный вид табов).
function chatIconBtn(tip, aria, open, lively) {
  const talk = el("button", "btn btn-sm btn-ico rchat");
  talk.append(icon("i-chat"));
  // Мягко моргающая рамка: работа пошла, и разговор с ней есть где смотреть.
  // Панель при этом никого никуда не уводит, человек решает сам.
  if (lively) talk.classList.add("chatlive");
  withTip(talk, tip);
  talk.setAttribute("aria-label", aria);
  talk.addEventListener("click", (ev) => {
    ev.stopPropagation();
    open();
  });
  return talk;
}

function rowChatBtn(project, row, works) {
  const lively = taskLively(project, row.id, works || shownWorks);
  // Адрес основного чата записи это сама запись: панель разрешает ID в
  // носителя журналом назначений, и разговор открывается тот же после
  // закрытия строки, простоя за порогом живости и перезапуска дашборда, а
  // повторный запуск не заводит второго (LLD DK-1422). Прежний выбор
  // run_chat держался живых признаков работы и умирал вместе с ними, а поля
  // run_chat и talk_chat остались «Работе агентов». Цель журнал пока не
  // называет, и её адрес открывается своей дорогой живого витка либо идущей
  // оболочки, строку же носителя цели положит свой писатель (DK-1431).
  return chatIconBtn(lively ? "Чат по задаче: работа идёт" : "Чат по задаче",
    "Чат по задаче " + row.id, () => { openChat(chatAddr(project, row.id)); }, lively);
}

// Кнопка стопа: красный квадрат в кружке рядом с отправкой. Прерывает ход, а не
// сессию: следующая реплика попадёт в тот же разговор с его памятью, а полное
// завершение живёт на экране задачи и в кнопке остановки конвейера.
//
// Плашка «думает...» гасится тут же, ответом самого стопа, а не опросом
// /status. Тот считает занятость и по хвосту транскрипта, где незакрытый
// вызов инструмента висит до получаса, и сразу после стопа этот срок не
// повод молчать о том, что известно уже сейчас (приёмка 2026-09-05).
//
// Ответ несёт state тем же словом, что несёт run_stopping строки доски
// (stopChatWork, замечание ревью 9). Фоновая работа жива, значит гасить
// плашку рано: сервер сам дожмёт всякий поднявшийся ход и снимет привязку,
// когда работа встанет, а до тех пор плашка называет то же самое, что видно
// в строке, и опрос busy.on не снят: он же и погасит её, когда опрос
// застанет сессию настоящей idle.
function chatStopBtn(project, st, busy) {
  const stop = el("button", "cstop");
  stop.title = "Стоп. Прервать текущий ход агента и сохранить сессию";
  stop.setAttribute("aria-label", stop.title);
  stop.append(icon("i-stop"));
  stop.addEventListener("click", (ev) => {
    ev.stopPropagation();
    stop.disabled = true;
    stopChat(project, st.sid)
      .then((r) => {
        if (r.state === "останавливается") busy.stopping(st.sid, r.message);
        else if (r.ok) busy.halt();
      })
      .catch(console.error)
      .finally(() => { stop.disabled = false; });
  });
  return stop;
}

async function stopChat(project, sid) {
  const r = await api(chatsURL(project) + "/" + encodeURIComponent(sid) + "/stop",
    { method: "POST", body: {} });
  sayResult(r.body.message || r.body.error || (r.ok ? "ход прерван" : "прервать не вышло"), !r.ok);
  return { ok: r.ok, state: r.body.state, message: r.body.message };
}

// Палец вместо мыши: у грубого указателя нет ни Shift под большим пальцем, ни
// привычки к Enter как отправке. Спрашивается это у самого браузера, а не
// угадывается по ширине окна: планшет с клавиатурой шире телефона, а указатель
// у него тот же.
function touchPointer() {
  try {
    return Boolean(window.matchMedia && window.matchMedia("(pointer: coarse)").matches);
  } catch (err) {
    return false;
  }
}

// Ответ задаче безадресной строкой: ручка та же, какой пользуется сторожок.
// Отдаётся тело ответа целиком, а не одна удача: ручка говорит, есть ли у
// задачи ведущая сессия, и от этого зависит, доставлена реплика или ждёт во
// входе. Пусто значит отказ ручки.
async function answerTask(project, id, text) {
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/tasks/" + encodeURIComponent(id) + "/message", { method: "POST", body: { text } });
  sayResult(r.body.message || r.body.error || (r.ok ? "ответ уехал" : "ответ не ушёл"), !r.ok);
  return r.ok ? (r.body || {}) : null;
}

// Ждёт ли ответа сама задача, а не разговор: строка стоит с вопросом, и живой
// сессии за ней нет. Цель этой дорогой не идёт и после DK-1009. Безадресную
// строку во входе задачи разбирает сторожок подъёмом конвейера (wake.go), а у
// цели подъём свой, и ответ ей уезжает обычной дорогой разговора: живой сессии
// в сокет, мёртвой резюмом, а при пустом списке чатов подъёмом первой репликой.
function chatWaitsTask(st) {
  if (st.isGoal || st.fresh || st.blank || !st.task) return false;
  // Отметка на доске сама по себе не меняет адресата отдельного чата app-server.
  if (st.sid && st.entry?.protocol && !st.entry.taskRun && st.wait?.source === "parked") return false;
  if (!st.wait || !st.wait.state) return false;
  return !st.entry || st.entry.state !== "live";
}

// Вопрос строки словами: состояние, источник, сам вопрос и адрес ответа. Висит
// подсказкой на поле ввода, а не отдельной плашкой: плашка над лентой заводила
// второе поле ответа рядом с обычным.
function waitChatTip(st, w) {
  if (!w || !w.state || !st.task) return "";
  const qs = w.questions || [];
  const kind = chatWay(st).kind;
  let where = " Ответ поднимет сессию задачи и уедет в неё.";
  if (kind === "task") {
    where = " Ответ уйдёт во вход задачи " + st.task +
      " безадресной строкой: по ней сторожок разбудит строку.";
  } else if (kind === "say") {
    where = " Ответ уйдёт живой сессии задачи.";
  } else if (kind === "goal") {
    where = " Ответ ляжет во «Входящие» файла цели " + st.task + ".";
  }
  return w.state + ", источник: " + (w.note || "не назван") + "." +
    (qs.length ? " Вопрос: " + qs.join("; ") : "") + where;
}

// Куда уйдёт реплика и почему. Мера приходит с сервера состоянием диалога, а
// не считается на глаз: ошибка тут стоит реплики, ушедшей мимо адресата.
function chatWay(st) {
  // Разговор с идущей оболочкой goal-run: реплика ложится строкой во
  // «Входящие» файла цели (ручка /goals/<ID>/message), виток берёт её
  // подхватом chat-in.py. Виток это `claude -p`, и /say поднял бы резюм
  // второго агента рядом с ним (DK-938). Стоящий цикл сюда больше не попадает:
  // его дверь ведёт дорогой задачи и поднимает сессию первой репликой
  // (DK-1009).
  if (st.goal) return { kind: "goal", off: false, why: "" };
  // Задача стоит с вопросом, а живой сессии за ней нет: обычная реплика
  // уходит безадресной строкой во вход задачи (ручка /tasks/<ID>/message), и
  // по ней сторожок будит строку. Адресованную мёртвой сессии реплику не взял
  // бы никто, а новый чат унёс бы ответ мимо ждущей строки. Раньше на этот
  // случай в панели стояла врезка со своим полем ответа, и над лентой было два
  // поля ввода сразу (POC ветки poc-chat).
  // Снятый и пересозданный разговор (поле gone) своей дороги тут больше нет.
  // Имя tmux-сессии реестр отдал другой записи, процесса у разговора не
  // осталось, и реплика едет обычной дорогой резюма: ручка /say поднимает
  // claude --resume под свежим именем, история продолжается, ответ приходит в
  // ту же ленту. Прежде панель гасила отправку и ставила пузырь «не
  // доставлено» с повтором и отменой, хотя сервер эту дорогу уже умел
  // (DK-1011). На сервере поле остаётся следом перезапуска работы.
  // Кончившаяся подписка: харнес берёт реплику клавишами так же охотно, как
  // живой, а хода ей не даёт и не даст до сброса окна (материал разбора
  // DK-647, немая смерть от ретрая). Причину и срок называет сервер, панель
  // только повторяет их над лентой, ввод при этом не гасится: реплика всё
  // равно уедет и встанет в очередь харнеса.
  if (st.entry && st.entry.quota) {
    return { kind: "quota", off: false, why: st.entry.quota };
  }
  if (chatWaitsTask(st)) return { kind: "task", off: false, why: "" };
  // Сессия конвейера поднимается: реплика отсюда ушла бы первым аргументом
  // клиента и подняла бы вторую сессию рядом с той, которую только что
  // запустили. Поле заперто на те секунды, пока сессия называет себя в реестре,
  // а плашка о подъёме стоит над ним.
  if (st.lift) {
    return { kind: "lift", off: true,
      hint: "сессия поднимается, ответить можно будет через несколько секунд", why: "" };
  }
  // Без назначенного разговора кнопка под полем запускает работу с текстом
  // из поля. Прежние беседы задачи доступны в списке шапки панели.
  // Спорный разбор миграции гасит ввод до выбора: реплика случайному
  // кандидату не уходит, разговор становится основным действием человека,
  // а не первой строкой в запертое поле (LLD DK-1422, решение 7).
  if (st.choice) {
    const words = {
      "спорно": "У записи несколько прежних разговоров: выберите основной, и панель откроет его ленту.",
      "общий": "Разговор касался нескольких записей: выберите основной либо начните новый.",
      "без транскрипта": "Прежние разговоры записи не читаются, транскрипта у них нет: начните новый основной чат."
    };
    return { kind: "choice", off: true,
      hint: "основной чат выбирается из прежних разговоров записи",
      why: words[st.choice.kind] ||
        "Основной чат записи выбирается из прежних разговоров." };
  }
  if (st.unassigned) {
    return { kind: "unassigned", off: false, why: "" };
  }
  if (st.fresh || !st.sid) return { kind: "new", off: false, why: "" };
  // Носитель записи без головы: ключ носителя разговором не разрешается, а
  // назначение живо. Реплика ложится безадресно во вход записи, её забирает
  // подхват следующего носителя, а строку работы поднимает лестница подъёма
  // (LLD DK-1422, решение 4). Ввод не гасится: потерянным адрес выглядит
  // только у разговора без записи за спиной.
  if (st.carrier && st.task) {
    return { kind: "task", off: false,
      why: "Носитель записи без головы: реплика уйдёт во вход записи " + st.task +
        ", её возьмёт следующий носитель" };
  }
  // Протухший адрес: писать некуда, и резюм по несуществующей сессии обещал бы
  // доставку, которой не будет. Причина стоит плашкой, ввод погашен.
  if (st.lost) {
    return { kind: "lost", off: true,
      why: "Чата с этим адресом больше нет: сессия снята или так и не " +
        "назвалась. Выберите диалог в шапке или начните новый кнопкой «+»." };
  }
  const state = st.entry ? st.entry.state : "dead";
  if (state === "live") return { kind: "say", off: false, why: "" };
  // Окна vscode отдельным случаем больше нет: канал самого клиента достаёт
  // любую живую сессию, и «пишите там» осталось бы отказом без причины.
  // Молчание тут честное: реплике есть куда ехать в обоих оставшихся случаях,
  // и объяснять человеку механику доставки на каждом экране незачем.
  return { kind: "resume", off: false, why: "" };
}

// Клин лечится сам. Плашки с кнопкой «Продолжить» тут больше нет вовсе: чат
// должен просто работать, а решение при твёрдом признаке клина одно и очевидно,
// и спрашивать человека незачем (решение пользователя). Твёрдость признака
// считает сервер полем heal, он же помнит перезапуски и не даёт лечить один
// разговор дважды подряд: снятие процесса необратимо.
//
// Лечение это два шага в строгом порядке. Сначала снятие зависшего процесса
// (Escape мёртвому терминалу подать некуда), потом резюм той же сессии.
// Недоставленные реплики к вводной резюма приклеит сервер. Второй шаг идёт
// только после удачи первого: резюм поверх живого зависшего клиента завёл бы
// второго агента на тот же разговор.

// Разговоры, которые лечатся прямо сейчас. Панель пересобирается на каждой
// перерисовке, и без памяти лечение уходило бы вторым заходом поверх первого.
const HEALING = new Set();

async function healWedge(project, st, busy) {
  const sid = st && st.sid;
  if (!sid || HEALING.has(sid)) return;
  HEALING.add(sid);
  try {
    const url = chatsURL(project) + "/" + encodeURIComponent(sid);
    const claim = await api(url + "/heal", { method: "POST", body: {} });
    // Отказ молчит. Сервер уже сказал в ленту всё, что надо было сказать, а
    // повторять это тревогой поверх ленты незачем.
    if (!claim.ok || !claim.body.claim) return;
    // Пока идёт лечение, состояние одно и честное. Прежде рядом с плашкой
    // клина мигало «агент работает...», хотя ход стоял намертво (снимок
    // пользователя).
    busy.heal();
    const kill = await api(url + "/stop", { method: "POST", body: { kill: true } });
    if (!kill.ok) {
      await api(url + "/heal", { method: "POST", body: { done: false } });
      busy.off();
      await repaintChat();
      return;
    }
    const r = await api(url + "/say", { method: "POST", body: { text: CHAT_UNWEDGE } });
    await api(url + "/heal", { method: "POST", body: { done: Boolean(r.ok) } });
    if (r.ok && r.body.way === "resume") chatWait(project, r.body.tmux).catch(console.error);
    busy.off();
    await repaintChat();
  } finally {
    HEALING.delete(sid);
  }
}

// Реплика, которой поднимается разговор после клина. Своих слов человек тут не
// говорил, и говорить за него нельзя: это заказ продолжения, а не его реплика.
const CHAT_UNWEDGE = "Разговор завис, процесс был снят и поднят заново. " +
  "Продолжай с того места, где остановился.";

// ---- Разлогиненный разговор (DK-466) ----
//
// Клиент с истёкшим входом отвечает служебной строкой на любую реплику и не
// делает ни хода. Прежде на экране это выглядело обычным разговором: отказ
// стоял пузырём в ленте, а состояние оставалось живым, и человек читал
// «Login expired» как ответ агента. Так встали два разговора DK-397 два дня
// подряд.
//
// От клина это отличается тем, что перезапуск сам по себе не лечит: пока на
// машине не сделан /login, поднятый заново клиент разлогинен ровно так же.
// Поэтому тут не самолечение, а плашка с порядком действий и кнопка на второй
// шаг. Признак разлогина считает сервер (поле login у разговора и пометка
// logout у ответа в ленте), панель английских слов не разбирает.

// Реплика, которой разговор поднимается после входа. Своих слов человек тут не
// говорил, и говорить за него нельзя: это заказ продолжения. Разбор поломки
// агенту не нужен, ему нужно дело: приложение названо, вход пройден, работа
// продолжается. Слова у видов входа одни, расходится только название
// приложения: две копии текста тут уже дважды разъезжались на правке.
const chatLoginDone = (app) =>
  "Аутентификация в " + app + " успешно пройдена. Продолжай работу.";

const CHAT_RELOGIN = chatLoginDone("Claude Code");
const CHAT_REDESIGN = chatLoginDone("Claude Design");

// Может ли дашборд перезапустить этот разговор. Чужое окно (vscode) он не
// поднимал, tmux-сессии у такого разговора нет, и снимать ему нечего: кнопка
// там обещала бы работу, которой не будет.
function loginFixable(st) {
  if (!st || !st.sid) return false;
  const e = st.entry;
  if (!e) return true;
  return Boolean(e.tmux) || e.state !== "live";
}

// Разлогин говорит с человеком лентой, а не щитком над полем ввода. Плашку
// пользователь на приёмке отверг прямо: «выглядит просто ужасающе, нужно
// сделать, чтобы весь процесс был в чате». Поэтому тут те же пузыри, что у
// разговора: сообщение о разлогине с двумя кнопками, ответ со ссылкой и полем
// кода, слова исхода. Стоит блок последним в разговоре, под лентой и над полем
// ввода, и лента его не перерисовывает: она живёт своими узлами.
function loginBubble(text) {
  const wrap = el("div", "msg");
  const bb = el("div", "bb");
  const foot = el("div", "mm", "дашборд");
  // Внутри записи входа живут кнопки, ссылка и поле кода. Стоят они в том же
  // пузыре, между словами и подписью: снаружи пузыря они читались бы отдельной
  // плашкой, от которой пользователь и отказался.
  const extras = [];
  let md = mdRender(text || "", chatFeedAt());
  const draw = () => bb.replaceChildren(md, ...extras, foot);
  draw();
  wrap.append(bb);
  // Строка ленты берётся тем же сборщиком, что у записи транскрипта: без неё
  // запись остаётся без левой колонки с нитью и кружком, то есть выглядит
  // гостем в ленте (замечание пользователя на приёмке).
  const row = feedRow(wrap, { role: "assistant" }, null, "");
  return {
    wrap, bb, row,
    // Слова переписываются перерисовкой пузыря: текст записи ленты живёт в
    // узле разметки, и подменять ему содержимое строкой значит терять разбор.
    say: (text) => { md = mdRender(text || "", chatFeedAt()); draw(); },
    bad: (on) => { bb.classList.toggle("loginbad", Boolean(on)); },
    own: (node) => { extras.push(node); draw(); },
  };
}

// ---- Вход в Claude Design (DK-920) ----
//
// Токен обычного входа доступа к макетам не несёт: api.anthropic.com отвечает
// на него 403 и просит /design-login. Из дашборда такой команды не подать, и
// работа с макетами вставала до терминала на машине, а с телефона не шла вовсе.
// Механика входа тут та же, что у /login, и блок в ленте один: расходятся
// команда в tmux и признак, по которому блок поднялся.

// Вид входа выбирает признак подъёма, а не человек: отказ сервера макетов даёт
// вход в Claude Design, разлогин клиента даёт обычный. Двух кнопок рядом нет,
// признаки приходят в разные моменты жизни разговора, и при обоих сразу заходы
// всё равно идут подряд (решение пользователя).
function loginWayOf(st) {
  const e = st && st.entry;
  return loginWayByFlags(e && e.design, e && e.login);
}

// Тот же выбор по двум признакам: их несёт и строка разговора при сборке панели,
// и опрос состояния при открытой панели.
function loginWayByFlags(design, login) {
  return design && !login ? "design" : "client";
}

// Порядок действий у обоих видов входа один, и говорится он одной фразой: две
// копии разошлись бы на первой же правке слов.
const LOGIN_AGAIN = "Войдите заново или нажмите «Перезапустить», если уже " +
  "прошли аутентификацию в консоли или другом чате.";

// Слова записи по виду входа. Расходится первая фраза: разлогин и отказ сервера
// макетов это разные беды, и назвать их одним словом нельзя.
const LOGIN_SAY = {
  client: {
    enter: "Войти",
    first: "Требуется повторная аутентификация. " + LOGIN_AGAIN,
    alien: "Требуется повторная аутентификация. Разговор поднят не дашбордом, " +
      "снять его отсюда нечем: сделайте /login на машине и перезапустите " +
      "разговор в том окне, где он идёт.",
    wake: CHAT_RELOGIN,
  },
  design: {
    enter: "Войти в Claude Design",
    first: "Требуется аутентификация Claude Design. " + LOGIN_AGAIN,
    alien: "Клиент не подключился к Claude Design. Разговор поднят не " +
      "дашбордом, снять его отсюда нечем: сделайте /design-login на машине и " +
      "перезапустите разговор в том окне, где он идёт.",
    wake: CHAT_REDESIGN,
  },
};

// Дорога входа зависит от того, где браузер. С самой машины клиент ловит код
// сам, и поле кода не показывается вовсе: шаг один, открыть ссылку. С другого
// устройства возврат вести некуда, и код набирается руками.
function loginTalk(project, st, busy) {
  const box = el("div", "msgs mlocal cbyetalk");
  box.hidden = true;
  // Вид едет в теле всех трёх ручек входа: на машине сессия входа одна, и
  // сервер по виду решает, тому ли диалогу достанется код авторизации.
  let way = loginWayOf(st);
  let words = LOGIN_SAY[way];
  const talk = { box, ask: "", lastUser: "", way };
  const first = loginBubble(words.first);
  box.append(first.row);
  // Кнопка входа рождается ниже, а слова её меняются вместе с видом: ссылка на
  // неё живёт тут, потому что дорога чужого окна до кнопки не доходит вовсе.
  let enterBtn = null;
  let alien = false;
  const setWay = (next) => {
    if (next === way || !LOGIN_SAY[next]) return;
    way = next;
    words = LOGIN_SAY[next];
    talk.way = next;
    first.say(alien ? words.alien : words.first);
    if (enterBtn) enterBtn.textContent = words.enter;
  };
  // Идущий вход это раскрытая запись, в которой человек уже нажал «Войти»: перед
  // ним стоит ссылка авторизации и поле кода, и гасить её пересчётом нельзя.
  let going = false;
  // Затишье после сделанного входа в макеты: прежний признак записи не вернёт,
  // потому что снимается он записью транскрипта, а её перезапущенный процесс
  // пишет через секунду-другую, и до неё опрос несёт всё тот же отказ. Вход в
  // клиента затишьем не закрыт: при обоих признаках заходы идут подряд, и после
  // входа в клиента остаётся вход в макеты.
  let hush = false;
  // Сброс записи под следующий заход. Ставится ниже, вместе с замком кнопок.
  let again = null;
  // Признак отказа приходит и при открытой панели: разговор умер, поднялся
  // заново и не подключился к серверу макетов, а состояние панели собрано
  // однажды. Блок тогда вставал только переоткрытием разговора (находка ревью).
  // Узнанный живой сервер его и гасит: пока пересчёт умел одно поднятие,
  // запись с кнопкой висела в ленте и после удачного входа, плашкой поверх
  // разговора (находка приёмки). Слова раскрытой записи пересчёт не переписывает: там
  // идёт вход, и менять их под рукой человека нельзя.
  talk.seen = (flags) => {
    if (!flags) return;
    const next = flags.design || flags.login
      ? loginWayByFlags(flags.design, flags.login)
      : "";
    if (!next) {
      // Молчание про макеты говорит о двух разных вещах, и гасить запись
      // годится только одна из них (замечание ревью). Живой сервер макетов
      // ответ называет своим полем, а «записи о серверах не видно» это ответ
      // без обоих полей: транскрипта не нашлось, и знать тут нечего. Прежде
      // запись с кнопкой гасило любое молчание, и человек оставался без кнопки
      // до переоткрытия разговора.
      if (!flags.designUp) return;
      // Повод записи кончился: разговор подключился и вход ему не нужен. Тем же
      // снятием кончается затишье, потому что следующий отказ это новая беда.
      hush = false;
      // Признаком гаснет запись входа в макеты: поднял её он, и другого хода
      // снять её нет. Записью разлогина клиента правит лента, служебной строкой
      // в ответе агента, и признак там опаздывает на срок памяти шапки
      // разговора: сняв её по молчанию признака, дашборд убрал бы запись,
      // которую лента подняла секунду назад.
      if (way === "design" && !going) box.hidden = true;
      return;
    }
    if (!box.hidden || (hush && next === "design")) return;
    // Беда сменилась после входа: запись поднимается заново и отпирает кнопки,
    // иначе она просила бы нажать то, чего на ней нет.
    if (talk.done && again) again();
    setWay(next);
    box.hidden = false;
  };
  if (!loginFixable(st)) {
    alien = true;
    first.say(words.alien);
    return talk;
  }

  // Метка стоит на строке ленты, а не на пузыре: строка и есть запись, её же
  // гасят и её же ищет стенд.
  const step = loginBubble("");
  step.row.classList.add("loginstep");
  step.row.hidden = true;
  const said = loginBubble("");
  said.row.classList.add("loginsaid");
  said.row.hidden = true;

  // Ссылка человеческая: адрес авторизации это четыреста знаков, и портянкой
  // он занимал весь экран. Полный адрес живёт в самой ссылке, а рядом стоит
  // кнопка копирования: вход с другого устройства начинается с того, что
  // адрес переносят руками.
  const linkRow = el("div", "loginrow");
  const link = el("a", "loginurl", "Страница входа Claude");
  link.target = "_blank";
  link.rel = "noopener";
  linkRow.append(link);
  step.own(linkRow);

  const codeRow = el("div", "loginrow");
  codeRow.hidden = true;
  const code = el("input", "logincode");
  code.type = "text";
  code.placeholder = "код авторизации";
  code.autocomplete = "off";
  code.setAttribute("aria-label", "Код авторизации");
  const send = el("button", "btn btn-sm btn-acc", "Подтвердить");
  codeRow.append(code, send);
  step.own(codeRow);
  box.append(step.row, said.row);

  const say = (text, bad) => {
    said.say(text || "");
    said.bad(bad);
    said.row.hidden = !text;
  };

  async function start() {
    say("", false);
    busy.heal();
    const r = await api(chatsURL(project) + "/login", { method: "POST", body: { kind: way } });
    busy.off();
    if (!r.ok) {
      say(r.body.error || "вход не поднялся", true);
      return;
    }
    step.say(r.body.way === "local"
      ? "Откройте страницу входа и пройдите аутентификацию. Код дашборд " +
        "возьмёт сам: браузер вернётся прямо в клиент."
      : "Перейдите по ссылке и пройдите процесс аутентификации. Далее " +
        "скопируйте код и введите его в поле ниже.");
    link.href = r.body.url;
    linkRow.replaceChildren(link, copyBtn(r.body.url));
    codeRow.hidden = r.body.way !== "code";
    step.row.hidden = false;
    going = true;
    if (r.body.way === "local") waitLoop().catch(console.error);
  }

  // Вход петлёй ждётся опросом: ручка стоит на поллинге панели и отвечает
  // «ещё идёт», пока человек в браузере.
  async function waitLoop() {
    for (;;) {
      const r = await api(chatsURL(project) + "/login/wait",
        { method: "POST", body: { kind: way } });
      if (r.ok && r.body && r.body.waiting) continue;
      if (!r.ok) {
        say(r.body.error || "вход не прошёл", true);
        return;
      }
      await done();
      return;
    }
  }

  async function sendCode() {
    const text = code.value.trim();
    if (!text) {
      say("Введите код, который показала страница входа.", true);
      return;
    }
    busy.heal();
    const r = await api(chatsURL(project) + "/login/code",
      { method: "POST", body: { code: text, kind: way } });
    busy.off();
    if (!r.ok) {
      // Отказ называется словами клиента целиком: человеку разбираться с
      // «OAuth error: Request failed with status code 400», а пересказ отнял
      // бы у него разбор.
      say(r.body.error || "код не отправился", true);
      return;
    }
    code.value = "";
    await done();
  }

  // После входа разговор поднимается сам и доделывает то, на чём встал:
  // человеку не за чем нажимать вторую кнопку, он уже сказал, чего хочет.
  // Кнопки на это время запираются и уходят с экрана. Гаснет блок приходом
  // свежего ответа в ленту, а это секунды, и в это окно второе нажатие
  // отправило бы тот же запрос вторым разом (замечание ревью).
  async function done() {
    talk.done = true;
    going = false;
    lock(true);
    step.row.hidden = true;
    say("Вход сделан. Поднимаю разговор и повторяю запрос, на котором он встал.", false);
    const up = await loginRestart(project, st, busy, talk.ask, words.wake);
    // Вход сделан, разговор поднят: поводу записи конец, и висеть ей в ленте
    // незачем. Перезапуск, который не вышел, запись оставляет: беда не кончилась,
    // и человеку сказано послать реплику ещё раз. Запись разлогина клиента гасит
    // свежий ответ в ленте, и отнимать у неё эту дорогу нечем: гашение удачей
    // разошлось бы с лентой, которая держит запись до ответа агента.
    if (!up || way !== "design") return;
    hush = true;
    box.hidden = true;
  }

  const row = el("div", "loginbtns");
  first.own(row);
  const enter = el("button", "btn btn-sm btn-acc", words.enter);
  enterBtn = enter;
  const go = el("button", "btn btn-sm", "Перезапустить");
  // Запертые кнопки и уходят с экрана: запертая кнопка на виду обещает работу,
  // которой по ней не будет.
  const lock = (on) => {
    enter.disabled = on;
    go.disabled = on;
    row.hidden = on;
  };
  const free = () => { if (!talk.done) lock(false); };
  // Следующий заход начинается с чистой записи: слова прежнего исхода говорят
  // про вход, который уже сделан, а раскрытый шаг был шагом того же входа.
  again = () => {
    talk.done = false;
    going = false;
    say("", false);
    step.row.hidden = true;
    lock(false);
  };
  // Запертость проверяет сам обработчик, а не только атрибут кнопки: атрибут
  // держит палец, а второе нажатие приходит и мимо него (повтор запроса из
  // очереди событий, чужой скрипт, стенд).
  enter.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (enter.disabled || talk.done) return;
    enter.disabled = true;
    start().finally(() => { if (!talk.done) enter.disabled = false; });
  });
  go.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (go.disabled || talk.done) return;
    lock(true);
    loginRestart(project, st, busy, talk.ask, words.wake).catch(console.error).finally(free);
  });
  row.append(enter, go);
  send.addEventListener("click", (ev) => {
    ev.stopPropagation();
    send.disabled = true;
    sendCode().finally(() => { send.disabled = false; });
  });
  code.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") send.click();
  });
  return talk;
}

// Ответ агента поднимает и гасит блок: служебная строка про истёкший вход
// (пометка сервера) поднимает, любой настоящий ответ гасит. Реплика человека
// состояния не трогает, но запоминается: это и есть запрос, который отказ
// оборвал, и после входа разговор доделывает именно его.
function loginSaw(talk, item) {
  if (!talk || !item) return;
  if (item.role === "user" && item.text) {
    talk.lastUser = item.text;
    return;
  }
  if (item.role !== "assistant" || !item.text) return;
  // Блок входа в Claude Design ответом агента не гаснет: сервер макетов молчит
  // до конца жизни процесса, а обычный ответ о нём не говорит ничего. Гаснет он
  // удачей самого входа и снятым признаком отказа, и обе дороги лежат в
  // loginTalk, при самой записи.
  if (talk.way === "design") return;
  talk.box.hidden = !item.logout;
  if (item.logout && talk.lastUser) talk.ask = talk.lastUser;
}

// Та же мера по всей ленте: записи доезжают четырьмя дорогами, и состояние
// считается по последнему ответу в приехавшем, а не по одной записи.
function loginSawAll(talk, list) {
  for (const item of list || []) loginSaw(talk, item);
}

// Перезапуск разлогиненного разговора: снять сессию и поднять её резюмом. Шаги
// те же и в том же порядке, что у самолечения клина, и порядок этот обязателен:
// резюм поверх живого клиента завёл бы второго агента на тот же разговор.
// Сессии, которой уже нет, снятие отвечает удачей («уже закрыта»), и резюм
// после него идёт как обычно. Реплика подъёма это прерванный запрос человека,
// когда он известен: разговор доделывает начатое, а не начинает с чистого
// листа. Своих слов человек в этом случае не говорил заново, и говорить за
// него нельзя, поэтому запасная реплика зовёт продолжить, а не выдумывает
// заказ. Слова запасной реплики приходят от блока входа. У обоих видов они
// одни, расходится только название приложения.
//
// Исход возвращается словом «да» или «нет»: запись входа гаснет удачей, а не
// самим нажатием, и без исхода она уходила бы и с неподнятого разговора.
async function loginRestart(project, st, busy, ask, wake) {
  const sid = st && st.sid;
  if (!sid) return false;
  const url = chatsURL(st.project || project) + "/" + encodeURIComponent(sid);
  busy.heal();
  const drop = await api(url + "/stop", { method: "POST", body: { drop: true } });
  if (!drop.ok) {
    busy.off();
    // Вход к этому месту принят, не вышел именно перезапуск: разговор живёт
    // в окне, которого у дашборда в реестре нет, и резюм поверх него поднял
    // бы второго агента. Сказать дорогу, а не красный сбой: живой клиент
    // возьмёт новый вход сам, стоит послать реплику ещё раз.
    sayResult("Вход принят, а перезапуститься не вышло: " +
      (drop.body.error || "сессию разговора не удалось снять") +
      ". Пошлите реплику ещё раз: живой разговор подхватит новый вход сам.", true);
    return false;
  }
  const text = String(ask || "").trim() || wake || CHAT_RELOGIN;
  const r = await api(url + "/say", { method: "POST", body: { text } });
  busy.off();
  if (!r.ok) {
    sayResult(r.body.error || "разговор не поднялся резюмом", true);
    return false;
  }
  if (r.body.way === "resume") chatWait(project, r.body.tmux).catch(console.error);
  sayResult(ask
    ? "разговор перезапущен: прерванный запрос повторён"
    : "разговор перезапущен: продолжение поднято резюмом");
  await repaintChat();
  return true;
}

// Подъём нового диалога и ожидание его ID. Сессия рождается позже команды, и
// ID приходит из реестра по имени tmux-сессии: дашборд опрашивает список, пока
// он не встанет, и переключается на живой диалог сам.
// chatSayWanted это разговор, заведённый только что нажатием «+». Курсор в поле
// ввода ставится ровно у него: человек, заводящий чат, собирается писать, и
// вторым нажатием в поле он платил за то, что и так сказал (замечание
// пользователя). Открытый прежний разговор фокус не перехватывает: туда
// приходят и читать, а на телефоне выехавшая клавиатура закрыла бы ленту, ради
// которой человек и пришёл.
let chatSayWanted = "";
let chatSayNode = null;

// chatSayFocusFresh ставит курсор в поле ввода свежего разговора. Зовётся после
// того, как панель встала в дерево: фокус на неприткнутом узле браузер молча
// теряет.
function chatSayFocusFresh(st) {
  const id = (st && (st.blank || st.addr)) || "";
  if (!chatSayWanted || chatSayWanted !== id) return;
  chatSayWanted = "";
  if (chatSayNode && !chatSayNode.disabled && chatSayNode.focus) chatSayNode.focus();
}

// chatBlankMake заводит разговор кнопкой «+». Заводится он на сервере, со
// своим ID, и с этой минуты живёт строкой списка: сессию поднимет первая
// реплика, а до неё разговор всё равно есть. Прежде нового чата не
// существовало нигде, кроме адреса вкладки («new», один на всю вкладку), и
// человек не мог ни увидеть его в списке, ни завести рядом второй, ни
// набрать в них разное (жалоба пользователя).
async function chatBlankMake(project, task, previous) {
  const listed = await api(chatsURL(project) + "?models=1");
  if (!listed.ok) {
    sayResult(listed.body.error || "список моделей не прочитался", true);
    return "";
  }
  const pick = chatModelPref(listed.body.models);
  const r = await api(chatsURL(project) + "/blank",
    { method: "POST", body: { id: task || "", model: pick.model, harness: pick.harness } });
  if (!r.ok || !r.body.id) {
    sayResult(r.body.error || "новый чат не завёлся", true);
    return "";
  }
  const entry = r.body.entry;
  chatSayWanted = r.body.id;
  if (!entry) {
    switchChat(r.body.id);
    return r.body.id;
  }
  const sameWindow = previous && previous.days === listed.body.days;
  // Запись готова к вводу. Список освежит меню при открытии.
  const created = {
    ...listed.body, entry, board: previous?.board,
    chats: [entry, ...(sameWindow ? previous.chats : [])],
    older: sameWindow && previous.older,
  };
  const addr = entry.project === route().proj ? entry.id : entry.project + CHAT_PROJ_SEP + entry.id;
  switchChat(addr, created);
  return r.body.id;
}

// chatDraftPush держит набранный текст при самой записи. У начатого разговора
// черновик держит вкладка, у незачатого держать его негде: транскрипта нет. Он
// же говорит уборке, что запись человеку нужна, и брошенной её не считают.
// Ссылки на вложения едут тем же черновиком: после перезагрузки вкладки блоки
// возвращаются на место по путям, сами файлы на сервере уже лежат.
function chatDraftPush(project, id, text, files) {
  if (!id) return;
  const body = { text };
  if (files) body.files = files;
  api(chatsURL(project) + "/" + encodeURIComponent(id) + "/draft",
    { method: "POST", body }).catch(console.error);
}

// chatModelKeep пишет модель незачатого разговора в его память: выбор, сделанный
// до первой реплики, обязан пережить перезагрузку вкладки и уехать в подъём.
function chatModelKeep(project, id, model, harness) {
  api(chatsURL(project) + "/" + encodeURIComponent(id) + "/model",
    { method: "POST", body: { model, harness } }).catch(console.error);
}

async function chatRaise(project, st, text, pick, onTmux) {
  const body = { text, model: pick.model, harness: pick.harness };
  if (st.task) body.id = st.task;
  // Ручная глубина едет подъёмом, а тратится его успехом: неудачный подъём
  // запуска не поднял, и выбор человека ждёт следующей попытки. Слова уровня
  // в самой реплике сильнее меню, и их разбирает уже сам агент.
  const effortAddr = st.task || st.addr;
  const effortSnapshot = pick.effortSnapshot || chatEffortSnapshot(project, effortAddr);
  const armEffort = Object.prototype.hasOwnProperty.call(pick, "effort") ? pick.effort : effortSnapshot.value;
  if (armEffort) body.effort = armEffort;
  // Подъём из записи пришивается к ней: разговор останется той же строкой
  // списка, на которой он начался, и адрес панели переедет на живую сессию сам.
  if (st.blank) body.chat = st.blank;
  const r = await api(chatsURL(project), { method: "POST", body });
  if (!r.ok) {
    if (r.body.unknown) return { held: r.body.error || "исход запуска не подтверждён" };
    return { failed: r.body.error || "чат не поднялся" };
  }
  // Слово way из ответа говорит, доехал ли выбор до агента: только тогда
  // ручная глубина считается потраченной, тем же правилом, что у реплики
  // и продолжения работы.
  const liftWay = String(r.body.way || "");
  if (liftWay === "start" || liftWay === "new" || liftWay === "resume" ||
      liftWay === "fresh" || liftWay === "appserver") chatEffortSpend(project, effortAddr,
        effortSnapshot.value === armEffort ? effortSnapshot : null);
  // Повтор уже выросшей записи и разговор чужого протокола называют адрес
  // сразу: панель открывает эту ленту без ожидания нового окна.
  if ((liftWay === "appserver" || liftWay === "new") && r.body.session) {
    chatLiftDrop(project, st.addr);
    return { session: r.body.session };
  }
  // Имя tmux уезжает вызвавшему сразу: он кладёт его в персист реплики, и
  // дорога к родившемуся диалогу переживает закрытие вкладки.
  if (onTmux) onTmux(r.body.tmux);
  return chatWait(project, r.body.tmux, st.addr);
}

// chatLookTmux спрашивает у сервера диалог по имени tmux-сессии: так дашборд
// узнаёт ID сессии, родившейся позже команды подъёма. Тем же ответом приезжает
// исход подъёма: сервер сверяет на этом заходе, жива ли поднятая сессия, и
// мёртвая называется словами с хвостом её терминала (DK-728). Ожидание кончается
// либо родившимся диалогом, либо причиной, а не молчанием до конца опроса.
async function chatLookTmux(project, name) {
  const list = await api(chatsURL(project) + "?tmux=" + encodeURIComponent(name));
  if (!list.ok) return { hit: null, dead: null };
  return { hit: (list.body.chats || [])[0] || null, dead: list.body.dead || null };
}

// Память о смерти подъёма. Сервер помнит её сам и повторит любому заходу, а тут
// она живёт ради панели: слова о смерти встают на место обещания «сессия
// вот-вот назовётся», и ждать больше нечего.
const chatDeadSaid = new Map();

function chatDeadKey(project, addr) {
  return String(project || "") + "/" + String(addr || "");
}

// Возврат говорит, новая ли это смерть: повторный заход опроса приносит ту же,
// и перерисовывать панель на каждый заход незачем.
function chatDeadSet(project, addr, dead) {
  if (!dead || !dead.why) return false;
  const key = chatDeadKey(project, addr);
  const was = chatDeadSaid.get(key);
  if (was && was.tmux === dead.tmux) return false;
  chatDeadSaid.set(key, dead);
  return true;
}

function chatDeadOf(project, addr) {
  return chatDeadSaid.get(chatDeadKey(project, addr)) || null;
}

// Смерть подъёма разом гасит ожидание: память подъёма снимается, панель
// перерисовывается словами о смерти, а тому, кто смотрит на другой экран,
// причина приезжает карточкой.
function chatDeadTell(project, addr, dead) {
  chatLiftDrop(project, addr);
  if (!chatDeadSet(project, addr, dead)) return;
  sayResult(dead.why, true);
  if (chatHere(project, addr)) repaintChatOnly();
}

// chatSewLoop опрашивает реестр, пока человек стоит на адресе addr, и
// пришивает панель к найденному диалогу: память адреса подъёма вычищается,
// панель переезжает на живой sid. Уводить человека с другого экрана нельзя,
// поэтому каждый заход сверяется с адресом панели.
// Панель уже стоит на этом адресе: пересобирать её незачем, а опрос реестра
// завести надо. Своего опроса её сборка не завела: имени сессии тогда ещё не
// было, оно рождается нажатием, которое идёт позже.
function chatSewHere(project, id, name) {
  if (!chatHere(project, id)) return;
  chatSewLoop(project, name, route().chat, 2000, 150).catch(console.error);
}

// Стоит ли панель на этом разговоре. Один и тот же разговор адресуется двумя
// видами хвоста, коротким и с проектом впереди, и сравнение строк считало их
// разными: опрос реестра после смены проекта бросал ждать родившуюся сессию на
// первом же заходе, а панель оставалась перед пустой лентой.
function chatHere(project, addr) {
  const rt = route();
  const here = chatAddrParts(rt.proj, rt.chat || "");
  const want = chatAddrParts(project, addr || "");
  return Boolean(addr) && here.project === want.project && here.addr === want.addr;
}

async function chatSewLoop(project, name, addr, step, tries) {
  for (let i = 0; i < tries; i += 1) {
    await new Promise((ok) => setTimeout(ok, step));
    if (!chatHere(project, addr)) return false;
    const look = await chatLookTmux(project, name);
    if (look.dead) {
      chatDeadTell(project, addr, look.dead);
      return "dead";
    }
    const hit = look.hit;
    if (hit) {
      chatLiftDrop(project, addr);
      chatMove(project, addr, hit.id);
      switchChat(hit.id);
      return true;
    }
  }
  return false;
}

// Ожидание ID поднятой сессии: она рождается позже команды и называет себя в
// реестре сама, первым своим ходом. Дорога одна на оба подъёма, и с кнопки
// нового чата, и с реплики в чат, у которого сессии не было.
//
// Обычно это секунды, но клиент бывает встаёт на вопросе в собственном
// терминале (доверие каталогу, логин), и тогда сессия не родится, пока человек
// не ответит там. Ошибкой такое ожидание не считается и на экран не идёт:
// реплика уже у клиента, аргументом запуска, и чат пришивается сам, как
// только сессия назовётся (прежний текст «ещё не назвала себя в реестре»
// читался провалом и хоронил первую реплику). Возврат: true это найденный
// диалог, "waiting" это ожидание сверх обычного, им пузырь первой реплики
// помечается причиной, но со счетов не снимается, "dead" это смерть поднятой
// сессии, названная сервером: ждать больше нечего, и причина уже в панели.
async function chatWait(project, name, addr) {
  for (let i = 0; i < 40; i += 1) {
    await new Promise((ok) => setTimeout(ok, 1500));
    const look = await chatLookTmux(project, name);
    if (look.dead) {
      chatDeadTell(project, addr || route().chat, look.dead);
      return "dead";
    }
    const hit = look.hit;
    if (hit) {
      // Память адреса подъёма переезжает к найденному диалогу: пузырь первой
      // реплики стоит, пока его не снимет эхо из ленты.
      if (addr) chatMove(project, addr, hit.id);
      switchChat(hit.id);
      return true;
    }
  }
  // Дальше опрос идёт фоном и реже: сессия назовётся, когда человек ответит
  // клиенту, и лента пришьётся без его действий здесь (охраняемый цикл
  // chatSewLoop переключает панель, только пока человек сам стоит на ней).
  chatSewLoop(project, name, addr, 5000, 60).catch(console.error);
  return "waiting";
}

// Причина на пузыре первой реплики, когда подъём идёт дольше обычного: не
// провал, а ожидание, у которого назван виновник. Подсказка короткая, без
// разбора ситуации (DK-1328).
const CHAT_WAIT_WHY = "сессия поднимается дольше обычного";

// Возраст хода словами для плашки: в первую минуту читаются секунды, дальше
// минуты с секундами, а после часа секунды в счётчике уже не разглядеть, и
// остаются часы с минутами.
function turnWord(sec) {
  const s = Math.max(0, Math.round(sec));
  if (s < 60) return s + " с";
  const mins = Math.floor(s / 60);
  if (mins < 60) return mins + " мин " + (s % 60) + " с";
  return Math.floor(mins / 60) + " ч " + (mins % 60) + " мин";
}

// Тот же возраст для строки списка: там ход подписан минутами. Секунды в
// списке только мельтешили бы, а список читают глазом по всей высоте.
function turnMinWord(sec) {
  const mins = Math.floor(Math.max(0, sec) / 60);
  if (mins < 1) return "меньше минуты";
  if (mins < 60) return mins + " мин";
  return Math.floor(mins / 60) + " ч " + (mins % 60) + " мин";
}

// Час и минута местных часов. localTime тут не годится: он спрашивает время у
// раскладки браузера, и на английской машине плашка сказала бы «11:19 PM», а
// человек в своих записях и в терминале видит 23:19.
function clockWord(at) {
  const d = new Date(at);
  if (!at || isNaN(d.getTime())) return "";
  return String(d.getHours()).padStart(2, "0") + ":" + String(d.getMinutes()).padStart(2, "0");
}

// Слова плашки о ходе: что агент делает прямо сейчас. Без записей ленты это
// «думает», записи приносят имя инструмента. Точек на конце нет, потому что
// следом идёт счётчик времени, и «думает..., 6 мин» читалось бы обрывком.
const BUSY_WORD = "думает";

// Токены хода словами: до тысячи целиком, дальше десятые килотокена с запятой.
function tokWord(v) {
  if (v < 1000) return Math.round(v) + " ток";
  return (v / 1000).toFixed(1).replace(".", ",") + "k ток";
}

// Род действия по слову: свой цвет и своя иконка у каждого рода (макет
// DK-919). Сетевые узнаются по имени: и WebFetch, и mcp__web_reader__webReader
// ходят в интернет, остальным именам достаётся шестерёнка.
function busyCat(word) {
  if (word === BUSY_WORD) return "think";
  if (word === "читает вывод") return "stream";
  if (word === "Bash") return "bash";
  if (word === "Read") return "read";
  if (word === "Edit" || word === "Write" || word === "NotebookEdit") return "edit";
  if (/web/i.test(word)) return "web";
  return "tool";
}

// Контуры иконок родов действия, из утверждённого макета DK-919. Внутри свои
// классы: анимация каждого рода живёт в style.css на них, а не тут.
const BUSY_SHAPES = {
  think: [
    ["path", { d: "M12 5a3 3 0 1 0-5.997.125 4 4 0 0 0-2.526 5.77 4 4 0 0 0 .556 6.588A4 4 0 1 0 12 18Z" }],
    ["path", { d: "M12 5a3 3 0 1 1 5.997.125 4 4 0 0 1 2.526 5.77 4 4 0 0 1-.556 6.588A4 4 0 1 1 12 18Z" }],
    ["path", { class: "sg", d: "M15 13a4.5 4.5 0 0 1-3-4 4.5 4.5 0 0 1-3 4" }],
    ["g", { class: "sy" }, [
      ["path", { d: "M6.003 5.125A3 3 0 0 0 6.401 6.5" }],
      ["path", { d: "M3.477 10.896a4 4 0 0 1 .585-.396" }],
      ["path", { d: "M6 18a4 4 0 0 1-1.967-.516" }],
      ["path", { d: "M19.967 17.484A4 4 0 0 1 18 18" }],
      ["path", { d: "M19.938 10.5a4 4 0 0 1 .585.396" }],
      ["path", { d: "M17.599 6.5a3 3 0 0 0 .399-1.375" }],
    ]],
  ],
  bash: [
    ["rect", { x: "3", y: "4.6", width: "18", height: "14.8", rx: "2.4" }],
    ["path", { d: "m7.2 9.3 2.9 2.7-2.9 2.7" }],
    ["rect", { class: "cur", x: "13.4", y: "13.2", width: "3", height: "3.2", rx: ".5", fill: "currentColor", stroke: "none" }],
  ],
  read: [
    ["path", { d: "M6.2 2.9h7.5l4.3 4.3V19a2.1 2.1 0 0 1-2.1 2.1H6.2A2.1 2.1 0 0 1 4.1 19V5a2.1 2.1 0 0 1 2.1-2.1Z" }],
    ["path", { d: "M13.5 3.1v4.3h4.3" }],
    ["path", { class: "ln", d: "M7.5 11.2h9" }],
    ["path", { class: "ln ln2", d: "M7.5 14.3h9" }],
    ["path", { class: "ln ln3", d: "M7.5 17.4h5.4" }],
  ],
  edit: [
    ["g", { class: "pen" }, [
      ["path", { d: "M4.4 19.5 5.5 15.9 16.7 4.7a2.05 2.05 0 0 1 2.9 2.9L8.4 17.8l-4 1.7Z" }],
    ]],
    ["path", { class: "dash", d: "M4.6 21.5h14.8" }],
  ],
  stream: [
    ["path", { d: "M2.8 12S6.3 5.9 12 5.9 21.2 12 21.2 12 17.7 18.1 12 18.1 2.8 12 2.8 12Z" }],
    ["circle", { class: "pup", cx: "12", cy: "12", r: "2.8", fill: "currentColor", stroke: "none" }],
  ],
  web: [
    ["circle", { cx: "12", cy: "12", r: "8.2" }],
    ["path", { d: "M3.8 12h16.4" }],
    ["path", { class: "mer", d: "M12 3.8c-4.4 4.7-4.4 11.7 0 16.4 4.4-4.7 4.4-11.7 0-16.4Z" }],
  ],
  tool: [
    ["circle", { cx: "12", cy: "12", r: "3.1" }],
    ["g", { class: "spin" }, [
      ["path", { d: "M12 3.1v2.7M12 18.2v2.7M3.1 12h2.7M18.2 12h2.7M5.7 5.7l1.9 1.9M16.4 16.4l1.9 1.9M18.3 5.7l-1.9 1.9M7.6 16.4l-1.9 1.9" }],
    ]],
  ],
};

// Иконка рода действия: svg 18px контуром, перекрашивается цветом строки.
function busyIcon(cat) {
  const svg = svgAttrs(svgEl("svg", "bico-svg"), {
    viewBox: "0 0 24 24", width: "18", height: "18", fill: "none",
    stroke: "currentColor", "stroke-width": "1.7",
    "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true",
  });
  const build = (nodes, into) => {
    for (const [tag, attrs, kids] of nodes) {
      const node = svgAttrs(svgEl(tag, attrs.class || ""), attrs);
      into.append(node);
      if (kids) build(kids, node);
    }
  };
  build(BUSY_SHAPES[cat] || BUSY_SHAPES.tool, svg);
  return svg;
}

// Индикатор живой работы агента (замечание третьего круга POC). После отправки
// реплики в ленте была тишина до готового ответа, и отправка была неотличима от
// непрошедшей. Индикатор встаёт под лентой сразу по нажатию и называет текущее
// действие словами (думает, имя инструмента) по записям транскрипта.
//
// Плашка это состояние чата, а не след нажатия (DK-893). Панель следит за
// состоянием с открытия и держит плашку, пока сервер говорит «занят»: ход,
// начатый до открытия панели, в чужом окне или до перезагрузки страницы, тоже
// её получает. Возраст хода и его токены приезжают тем же ответом (метка смены
// состояния в реестре клиента, сумма выхода по транскрипту), и по ним в плашке
// идёт секундный счётчик и счётчик токенов.
//
// Гаснет плашка только ответом опроса, где сервер назвал сессию свободной
// (DK-919). Текст ассистента между вызовами инструментов ходом не кончается, и
// прежнее гашение по первой же фразе оставляло пустоту под лентой на девятнадцать
// минут из двадцати. Вид строки это утверждённый макет DK-919: иконка рода
// действия со своей анимацией, слово действия с блеском того же цвета, время и
// токены хода спокойными счётчиками.
function makeBusy(project, box, ringWorking) {
  const row = el("div", "busyrow");
  row.hidden = true;
  const pic = el("span", "bicon");
  const what = el("span", "bword", BUSY_WORD);
  if (ringWorking) what.setAttribute("aria-live", "polite");
  const meta = el("span", "bmeta");
  const clock = el("span", "bclock");
  const sep = el("span", "bsep", ",");
  const tok = el("span", "btok");
  meta.append(clock, sep, tok);
  row.append(pic, what, meta);
  box.append(row);
  let poll = null;
  let statusRequest = 0;
  let beat = null;
  let stop = 0;
  // Время последней отправленной реплики. Опрос сразу после неё не должен
  // читать молчащий реестр как «агент закончил» (замечание 18), а без своей
  // переменной под эту метку опрос падал в try и глушился пустым catch: off()
  // этим путём не срабатывал никогда, индикатор жил только до своего LIMIT.
  let shownAt = 0;
  // Сессия, за состоянием которой панель следит, пока открыта.
  let watched = "";
  // Чем агент занят и когда начался ход. Слово и род приходят из ленты, время
  // и токены с сервера, а рисуются они одной строкой: «думает 6 мин 12 с,
  // 11,8k ток».
  let word = BUSY_WORD;
  let cat = busyCat(word);
  const appActions = new Map();
  let turn = "";
  let since = 0;
  let tokens = -1;
  // Плашка держит своё слово, а не слово опроса. «keep» это состояние, которое
  // опросу не перебить (подъём, лечение, остановленный разговор, пропажа);
  // «poll» это дожим стопа и явный конец хода, который опрос как раз и
  // снимает, застав сессию настоящей idle (DK-716).
  let hold = "";
  let icon = null;
  const draw = () => {
    if (row.hidden || hold) return;
    if (what.textContent !== word) what.textContent = word;
    if (ringWorking && what.title !== word) what.title = word;
    if (!icon || icon.cat !== cat) {
      icon = { cat, node: busyIcon(cat) };
      pic.replaceChildren(icon.node);
    }
    row.dataset.cat = cat;
    clock.textContent = since ? turnWord((Date.now() - since) / 1000) : "";
    tok.textContent = tokens >= 0 ? tokWord(tokens) : "";
    sep.hidden = !clock.textContent || !tok.textContent;
    meta.hidden = !clock.textContent && !tok.textContent;
  };
  // Счётчик тикает своим таймером, а не опросом: опрос ходит раз в полторы
  // секунды, и время в плашке шло бы рывками через секунду на третью.
  const beatOff = () => {
    if (beat) beat();
    beat = null;
  };
  const beatOn = () => {
    beatOff();
    beat = pollEvery(1000, draw);
  };
  const off = () => {
    row.hidden = true;
    ringWorking?.(false);
    row.classList.remove("stop", "note");
    hold = "";
    word = BUSY_WORD;
    cat = busyCat(word);
    turn = "";
    since = 0;
    tokens = -1;
    beatOff();
  };
  // Явный конец хода (стоп кнопкой, причина на пузыре): плашка гаснет сейчас,
  // не дожидаясь опроса, но занятость, которую сервер ещё видит по хвосту
  // транскрипта или по полю реестра, её обратно не поднимет. Снимает это
  // состояние тот же опрос, застав сессию свободной, как у дожима стопа
  // (DK-716).
  const halt = () => {
    off();
    hold = "poll";
  };
  // Слежение снимается уходом с панели, а не гашением плашки: пока разговор на
  // экране, следующий ход поднимет её сам, хоть начат он отсюда, хоть из
  // терминала на другой машине.
  const shut = () => {
    statusRequest += 1;
    off();
    watched = "";
    if (poll) poll();
    poll = null;
  };
  const readAction = (item) => {
    if (!item) return;
    if (ringWorking) {
      if (!turn || item.app?.turnId !== turn) return;
    } else {
      const at = item.time ? Date.parse(item.time) : 0;
      if (since && at && at < since - 1500) return;
    }
    stop = Date.now() + LIMIT;
    if (item.role === "thinking") { word = BUSY_WORD; cat = "think"; }
    if (item.role === "tool") {
      const tool = item.tool || "инструмент";
      const command = ringWorking && item.args?.command;
      word = command ? tool + ": " + command : tool;
      cat = busyCat(tool);
    }
    if (item.role === "toolout") { word = "читает вывод"; cat = "stream"; }
  };
  // Плашка встаёт по состоянию чата: at это начало хода местными
  // миллисекундами, ноль значит, что времени начала нам не сказали (клиент без
  // метки), и плашка тогда горит без счётчика. Свежий подъём начинается словом
  // по умолчанию: слово приехавшей следом записи ленты честнее вчерашнего.
  const lift = (at, nextTurn = "") => {
    hold = "";
    const fresh = row.hidden || Boolean(ringWorking && (turn !== nextTurn || since !== at));
    turn = nextTurn;
    row.hidden = false;
    ringWorking?.(true);
    row.classList.remove("stop", "note");
    since = at || 0;
    if (fresh) {
      word = BUSY_WORD;
      cat = busyCat(word);
      tokens = -1;
      readAction(appActions.get(turn));
    }
    draw();
    if (since) beatOn();
  };
  // Слова плашки без хода: подъём, лечение, остановка, пропажа. Иконки и
  // счётчиков тут нет, состояние называет себя одним текстом, stop красит его
  // цветом «Стопа» строки задачи. Счётчики стираются и из узла, а не только
  // стилями: след прежнего хода не должен дотягиваться до нового состояния.
  const said = (text, stopStyle) => {
    row.hidden = false;
    ringWorking?.(false);
    if (ringWorking) what.title = text;
    row.classList.toggle("stop", Boolean(stopStyle));
    row.classList.add("note");
    since = 0;
    tokens = -1;
    beatOff();
    clock.textContent = "";
    tok.textContent = "";
    sep.hidden = true;
    meta.hidden = true;
    what.textContent = text;
  };
  // Процесс пропал посреди хода: реестр помнит «busy», а сессии за ним больше
  // нет. Слова тут другие, чем у размышления и у остановленного разговора:
  // человек ждал ответа и должен знать, что ждать больше нечего.
  const gone = (at) => {
    hold = "keep";
    const when = clockWord(at);
    said("агент пропал" + (when ? " в " + when : "") +
      " посреди хода: реплика поднимет разговор снова", true);
  };
  const apply = (b) => {
    if (b.quota) {
      hold = "";
      stop = Date.now() + LIMIT;
      said(b.quota, true);
      return;
    }
    if (b.consent || b.waitingForUser) { off(); return; }
    if (b.gone) return gone(b.at);
    if (!b.live) {
      // Процесса нет, и хода нам никто не обещал: плашке гореть не о чем.
      // Остановленный разговор и подъём сессии тут не трогаются, они и стоят
      // на том, что процесса нет.
      if (hold !== "keep") off();
      return;
    }
    if (!b.busy) {
      // Занятость сервер считает по транскрипту, а не по полю реестра: у
      // сессий vscode оно пустое всегда. Тишина в журнале в первые секунды
      // после реплики это не «агент закончил», а «агент ещё не начал писать»,
      // и гасить по ней нельзя (замечание 18).
      if (shownAt && Date.now() - shownAt < 6000) return;
      // Конец хода называет только этот ответ. Текст ассистента в ленте
      // ходом не кончается, и гашение по нему оставляло пустоту под лентой
      // на весь остаток хода (DK-919).
      if (hold !== "keep") off();
      return;
    }
    // Занятость подтверждена: потолок молчания отодвигается, и плашка гаснет
    // теперь только там, где замолчал сам опрос, а не по своему сроку.
    stop = Date.now() + LIMIT;
    if (ringWorking) shownAt = 0;
    if (hold) return;
    const at = ringWorking && b.since ? b.since :
      (typeof b.sec === "number" ? Date.now() - b.sec * 1000 : 0);
    const nextTurn = b.turnId || "";
    // У терминальных чатов начало считается по округлённому возрасту.
    // Codex передаёт точную метку и ID подтверждённого хода.
    const changed = ringWorking ? turn !== nextTurn || since !== at : Math.abs(at - since) > 2500;
    if (row.hidden || !since || !at || changed) lift(at || since, nextTurn);
    if (typeof b.tok === "number") tokens = b.tok;
    draw();
  };
  // Индикатор не висит вечно ни при какой поломке, но срок его меряется
  // молчанием опроса, а не длиной хода (DK-893). Ход длиннее срока плашку не
  // гасит: каждый ответ «занят» отодвигает срок, и гаснет она там, где сервера
  // не слышно вовсе.
  const LIMIT = 10 * 60 * 1000;
  const later = (ms) => {
    if (poll) poll();
    // Плашка занятости идёт первым рядом догона: человек возвращается на
    // вкладку ради ответа агента, и ждать ступеньки тут нечего.
    poll = pollOnce(ms || 1500, () => { poll = null; tick().catch(console.error); }, true);
  };
  const tick = async () => {
    if (!watched) return;
    const request = ++statusRequest;
    try {
      const r = await api(chatsURL(project) + "/" + encodeURIComponent(watched) + "/status");
      if (request !== statusRequest) return;
      if (r.ok) {
        apply(r.body);
        // Тем же ответом едут признаки входа: состояние разговора меняется под
        // открытой панелью, и читает его пока только этот опрос.
        if (out.onState) out.onState(r.body);
      }
    } catch (err) {
      // Обрыв связи не гасит индикатор: работа идёт, видно её просто нечем.
    }
    if (request !== statusRequest) return;
    if (!row.hidden && !hold && Date.now() > stop) off();
    later();
  };
  // Слушатель состояния разговора. Плашка занятости читает из ответа своё, а
  // признаки входа нужны блоку в ленте, и второго опроса того же ответа ради
  // них не заводится.
  const out = {
    onState: null,
    // Слежение за чатом с открытия панели. Первый опрос идёт сразу: ход,
    // который шёл до открытия, человек должен увидеть в тот же миг, а не через
    // полторы секунды пустой ленты.
    watch(sid) {
      if (!sid) return;
      watched = sid;
      tick();
    },
    on(sid) {
      // Уже начатый опрос мог прочитать состояние прежнего хода.
      statusRequest += 1;
      watched = sid || watched;
      // Ход начался нажатием, и начало его известно без сервера: счётчик
      // пойдёт с нуля, а первый же ответ опроса его выправит.
      lift(Date.now());
      stop = Date.now() + LIMIT;
      shownAt = Date.now();
      // Первый опрос с задержкой: реестр помечает сессию занятой не мгновенно,
      // и мгновенный опрос застал бы ещё idle и погасил индикатор сразу.
      later(2500);
    },
    // Подъём сессии нового чата: опрашивать нечего, сессии ещё нет, но и
    // пустота под пузырём читалась как «ничего не происходит» (замечание
    // пользователя по снимку). Плашку гасит пришивание ленты (уход с панели),
    // причина на пузыре (onHeld) либо свой предельный срок. Слова тут про
    // агента, а не про сессию: сессия это наше устройство, человек ждёт того,
    // с кем говорит.
    raise() {
      hold = "keep";
      said("агент запускается, это несколько секунд");
    },
    // Слова тут про дело человека, а не про наше устройство. «Разговор
    // перезапускается» это мы снимаем процесс клиента и поднимаем его резюмом,
    // и человеку в этом нет ничего: «совершенно непонятно, зачем это видеть
    // пользователю и что это значит» (замечание пользователя). Ему нужно
    // знать, кто пропал, надолго ли и не потерялось ли сказанное.
    heal() {
      hold = "keep";
      said("агент возвращается, это несколько секунд, сказанное не потеряно");
    },
    // Разговор без процесса: индикатор не прячется, а сразу встаёт остановкой
    // вместо отдельной строки с кнопкой (DK-701). Молчание тут неотличимо от
    // живого разговора, и человек не знал, поднимется ли чат от реплики
    // (замечание пользователя про разговор из архива). Слово красится цветом
    // «Стопа», опрос не заводится: поднимать нечего, пока не написана реплика.
    stopped() {
      hold = "keep";
      said("разговор остановлен: реплика поднимет его снова", true);
    },
    // Дожим стопа (замечание ревью 9, DK-716). Ход прерван, а фоновые
    // субагенты ещё пишут: сервер сам дожмёт всякий поднявшийся ход
    // (stopwait.go) и снимет привязку, когда работа встанет. Плашка не
    // гаснет молча, а называет то же самое, что несёт «Стоп» строки доски
    // (run_stopping), и опрос не снимается: он же и погасит её сам, когда
    // застанет сессию настоящей idle, без нового нажатия.
    stopping(sid, text) {
      watched = sid || watched;
      hold = "poll";
      said(text || "стоп: фоновая работа ещё идёт, привязка снимется сама", true);
      stop = Date.now() + LIMIT;
      later();
    },
    // Запись транскрипта говорит, чем агент занят прямо сейчас: размышления,
    // вызов инструмента, чтение вывода. Сама запись состояние плашки не меняет:
    // текст ассистента между инструментами ходом не кончается, и гасится плашка
    // только ответом опроса (DK-919). Остановку запись не трогает тем более:
    // пока «Стоп» этого состояния не снят явным on(), проезжающая мимо запись
    // статики значения не имеет.
    saw(item) {
      // При открытии работающего чата лента может приехать раньше /status.
      const itemTurn = ringWorking && item.app?.turnId;
      if (itemTurn && ["thinking", "tool", "toolout"].includes(item.role)) {
        appActions.delete(itemTurn);
        appActions.set(itemTurn, item);
        if (appActions.size > 3) appActions.delete(appActions.keys().next().value);
      }
      if (row.hidden || hold) return;
      readAction(item);
      draw();
    },
    off,
    halt,
    shut,
  };
  return out;
}

// Свои реплики, ещё не вернувшиеся из транскрипта. Пузырь встаёт в ленту сразу
// по нажатию, как в мессенджерах: ждать, пока клиент запишет реплику в журнал и
// её принесёт поток, значит показывать человеку пустоту в ответ на отправку.
// Дубля от этого нет: пришедшее из потока эхо узнаётся по тексту среди свежих
// реплик человека и заменяет собой местный пузырь (замечание пятого круга POC).
// Живое выделение в блоке постановки. Берётся оно ровно оттуда: выделение в
// ленте, в чужой карточке или в поле ввода контекстом не считается, иначе к
// реплике липло бы всё, что человек когда-то подсветил мышью. Файл называется
// самим блоком (data-file), чтобы агент знал, что именно ему показали.
function grabSelection() {
  const sel = window.getSelection ? window.getSelection() : null;
  if (!sel || sel.isCollapsed) return null;
  const text = String(sel.toString() || "");
  if (!text.trim()) return null;
  const node = sel.anchorNode;
  const host = node && (node.nodeType === 1 ? node : node.parentNode);
  const view = host && host.closest ? host.closest(".fview") : null;
  if (!view) return null;
  return { file: (view.dataset && view.dataset.file) || "постановка", text };
}

// Префикс выделения. Текст едет как есть, вместе с кавычками и переносами:
// править чужой текст по дороге нельзя, агент должен увидеть ровно то, что
// человек выделил. Разделитель это закрывающий тег на своей строке, поэтому
// внутри выделения он не встретится случайно.
// Снимок ужимается перед отправкой. Ретина-экран отдаёт png в несколько
// мегабайт, внешний вход рубит такое тело своим 413, и до дашборда оно не
// доезжает вовсе (жалоба пользователя: локально работало, снаружи нет).
// Длинная сторона сводится к потолку, картинка перекодируется в jpeg, и, пока
// тело длиннее предела, качество с размером понижаются шагами. Мелкую
// картинку (иконка, кусок текста) трогать незачем: png там и меньше, и чётче.
const SHOT_SMALL = 120 * 1024;
const SHOT_BYTES = 900 * 1024;
const SHOT_STEPS = [[1600, 0.85], [1600, 0.7], [1200, 0.6], [900, 0.5]];

// Длина тела: base64 длиннее самих данных на треть, и считать надо байты, а
// не буквы, иначе предел срабатывал бы раньше времени.
function shotBytes(dataURL) {
  const text = String(dataURL || "");
  const cut = text.indexOf(",");
  return Math.floor((cut >= 0 ? text.length - cut - 1 : text.length) * 3 / 4);
}

function loadImage(src) {
  return new Promise((ok, no) => {
    const img = new Image();
    img.onload = () => ok(img);
    img.onerror = () => no(new Error("картинка не разобралась"));
    img.src = src;
  });
}

// Один шаг сжатия: перерисовка в холст нужного размера и вывод в jpeg.
function shotDraw(img, side, quality) {
  const w = img.width || 0;
  const h = img.height || 0;
  if (!w || !h) return "";
  const k = Math.min(1, side / Math.max(w, h));
  const c = document.createElement("canvas");
  c.width = Math.max(1, Math.round(w * k));
  c.height = Math.max(1, Math.round(h * k));
  const ctx = c.getContext && c.getContext("2d");
  if (!ctx) return "";
  // Под jpeg нужен непрозрачный низ: прозрачности он не умеет, и на её месте
  // вышла бы чернота.
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(0, 0, c.width, c.height);
  ctx.drawImage(img, 0, 0, c.width, c.height);
  return c.toDataURL("image/jpeg", quality);
}

// Среда без холста (старый браузер, стенд) картинку не ужимает, а отправляет
// как есть: молча потерять вложение хуже, чем упереться в предел входа.
async function shrinkShot(pic) {
  if (!pic || !pic.data || shotBytes(pic.data) <= SHOT_SMALL) return pic;
  let img = null;
  try {
    img = await loadImage(pic.data);
  } catch (e) {
    return pic;
  }
  let best = "";
  for (const [side, quality] of SHOT_STEPS) {
    const out = shotDraw(img, side, quality);
    if (!out) break;
    best = out;
    if (shotBytes(out) <= SHOT_BYTES) break;
  }
  if (!best) return pic;
  return { data: best, kind: "image/jpeg", name: pic.name || "снимок" };
}

// Префикс картинки: агент читает файл сам, поэтому ему нужен путь, а не байты.
// Форма та же, что у выделения: строка перед репликой, разбирает её сервер.
function shotPrefix(path) {
  return '<screenshot file="' + path + '">\nвставлен снимок экрана\n</screenshot>\n';
}

// Префикс фрагмента той же формой: путь для агента, размер в строке-теле, чтобы
// и человек по эху видел, сколько лежит во вложении.
function fragPrefix(path, bytes) {
  const kb = Math.max(1, Math.round((bytes || 0) / 1024));
  return '<fragment file="' + path + '">\nвставлен фрагмент ' + kb + ' КБ\n</fragment>\n';
}

// Префиксы всех вложений реплики: снимки, потом фрагменты, перед словами
// человека. Порядок тот же, в каком их снимает сервер, иначе эхо и пузырь
// разойдутся в том, что считать словами.
function attachPrefix(list) {
  let out = "";
  for (const c of list || []) {
    if (!c.path) continue;
    out += c.kind === "image" ? shotPrefix(c.path) : fragPrefix(c.path, c.bytes);
  }
  return out;
}

// Пикер элементов экрана. Замечание про место на экране человек описывает
// словами («та строка с рангом слева»), и исполнитель ищет это место в app.js
// наугад. Пикер даёт ткнуть в само место: в реплику уезжает описатель, по
// которому место находится грепом по говорящим классам.
//
// В реплику едет не живой узел, а снимок, снятый в момент нажатия: экран
// перерисовывается каждые несколько секунд, и ссылка на узел к отправке уже
// протухла бы.
const PICK_TEXT_MAX = 120;

// pickAttrs собирает говорящие атрибуты узла: id, data-поля и ID задачи. У
// строк задач он и различает двадцать одинаковых строк.
function pickAttrs(node) {
  const out = [];
  if (node.id) out.push("id=" + node.id);
  const data = node.dataset || {};
  for (const name of Object.keys(data)) {
    const said = String(data[name] || "");
    if (said) out.push("data-" + name + "=" + foldPeek(said, 40));
  }
  return out;
}

function pickWord(node) {
  const cls = String(node.className || "").trim().split(/\s+/).filter(Boolean);
  return (node.tagName || "div").toLowerCase() + (cls.length ? "." + cls.join(".") : "");
}

// pickOf снимает описатель узла: сам узел, его говорящие атрибуты, обрезанный
// текст, пара уровней родителей и экран из адреса.
function pickOf(node) {
  const chain = [];
  let up = node.parentNode;
  for (let i = 0; i < 2 && up && up.tagName; i += 1) {
    chain.push(pickWord(up));
    up = up.parentNode;
  }
  const text = String(node.textContent || "").replace(/\s+/g, " ").trim();
  return {
    what: pickWord(node),
    attrs: pickAttrs(node),
    text: foldPeek(text, PICK_TEXT_MAX),
    chain,
    screen: String(location.hash || "").replace(/^#/, ""),
  };
}

// pickSay это одна строка описателя, какой её увидит агент.
function pickSay(pick) {
  const bits = [pick.what];
  if (pick.attrs.length) bits.push(pick.attrs.join(" "));
  if (pick.text) bits.push("«" + pick.text + "»");
  if (pick.chain.length) bits.push("внутри " + pick.chain.join(" < "));
  return bits.join(", ");
}

// Блок описателей стоит префиксом реплики, той же дорогой, что и выделение
// текста. Вид блока свой: выделение это чужие слова, а тут места экрана.
function pickPrefix(list) {
  const screen = (list[0] && list[0].screen) || "";
  return '<picked screen="' + screen + '">\n' +
    list.map((p) => "- " + pickSay(p)).join("\n") + "\n</picked>\n";
}

// pickZone отвечает, можно ли ткнуть в этот узел. Панель разговора из зоны
// выбора исключена: там стоят сами фишки и поле ввода, и тыкать в них незачем.
function pickZone(node) {
  if (!node || !node.tagName) return false;
  return !(node.closest && node.closest("#cpanel"));
}

function selPrefix(sel) {
  return '<selection file="' + sel.file + '">\n' + sel.text + "\n</selection>\n";
}

// Очередь исходящих панели: неушедшая реплика не пропадает с перезагрузкой и
// дожимается сама. Кнопок в пузыре нет вовсе (DK-1011): дожим это дело
// дашборда, а не человека. Телефон теряет связь в метро и в лифте, и реплика,
// набранная там, уходила в никуда, стоило закрыть вкладку.
//
// Хранится только неудача: удачно ушедшая реплика живёт журналом разговора на
// сервере (outbox.go), а «отправляется...» в момент закрытия вкладки редкость,
// и восстанавливать её значило бы слать второй раз то, что уже уехало.
const ECHO_KEY = "devkit.chat.pend.";
// Ключ записи очереди исходящих: он и есть имя реплики для сервера. Одна
// запись это один ключ, сколько бы попыток она ни пережила, и по нему сервер
// отбрасывает повтор, ответ на который до панели не доехал (живой случай: пять
// одинаковых копий одной реплики в одной сессии).
let msgSeq = 0;
function msgKey() {
  msgSeq += 1;
  return "m-" + Date.now().toString(36) + "-" + msgSeq + "-" +
    Math.floor(Math.random() * 1e6).toString(36);
}
// Шаг автодожима: первая пауза короткая, дальше удвоение до потолка, чтобы
// сутки без связи не обернулись тысячами запросов. Те же числа, что у очереди
// «Входящих» (OUTBOX_FIRST, OUTBOX_MAX): очередь одна по смыслу.
const ECHO_FIRST = 2000;
const ECHO_MAX = 60000;

function echoRead(project, addr) {
  try {
    const raw = JSON.parse(localStorage.getItem(ECHO_KEY + project + "/" + addr) || "[]");
    if (!Array.isArray(raw)) return [];
    // Восстановленное отдаётся как записано, вместе со временем отправки:
    // судьбу «отправляется» решает не сам факт перерисовки, а прошедший с
    // отправки срок, и считает его makeEcho от born из персиста.
    // tmux это имя сессии, которую подняла эта реплика: по нему панель,
    // вернувшаяся на адрес new, пришивает себя к родившемуся диалогу.
    return raw.filter((m) => m && (m.text || m.wire || m.clips?.length || m.selection || m.proposal)).map((m) => ({
      text: String(m.text || ""), wire: String(m.wire || m.text || ""),
      clips: Array.isArray(m.clips) ? m.clips : [],
      wireReady: m.wireReady ?? Boolean(m.wire || m.text),
      effortSnapshot: m.effortSnapshot || { value: "", revision: "" },
      born: m.born || Date.now(), scenario: m.scenario || null, proposal: m.proposal || null, selection: m.selection || null, launch: m.launch || null, unknown: Boolean(m.unknown),
      state: m.state === "held" || m.state === "wait" || m.state === "sent" ? m.state : "bad",
      why: m.why ? String(m.why) : "",
      tmux: m.tmux ? String(m.tmux) : "",
      // Простой реплики считается с первой попытки: дожим заводит новую запись
      // с тем же ключом, и без своего поля порог снятия отсчитывался бы
      // заново с каждой попыткой (DK-1379). Записи, лежащие с прежней правки,
      // берут временем рождения.
      since: m.since || m.born || Date.now(),
      // Очередь и задача переживают перезагрузку вместе с пузырём: реплика,
      // легшая во вход задачи, обязана и после неё называть очередь, а не
      // недоставку. Прежде оба поля писались в персист и не читались из него.
      queue: Boolean(m.queue), refused: Boolean(m.refused),
      appMessageID: m.appMessageID ? String(m.appMessageID) : "",
      task: m.task ? String(m.task) : "",
      // Ключ записи переживает перезагрузку вместе с ней: по нему сервер узнаёт
      // повтор, а вкладка, поднятая заново, шлёт ту же запись, а не новую.
      id: m.id ? String(m.id) : msgKey(), persistedClaim: Boolean(m.id),
    }));
  } catch (err) {
    // Приватное окно запрещает хранилище: панель тогда живёт без памяти о
    // неушедшем, но работает.
    return [];
  }
}

// Причина у пузыря, пережившего перерисовку или перезагрузку до подтверждения.
// Сама отправка успела уйти, но эха из транскрипта панель ещё не видела.
// Прежде тут стояло «эхо из транскрипта», то есть наше устройство целиком:
// человеку нужно знать, дошло ли.
const ECHO_LOST_WHY = "дошло ли, неизвестно";

// Слова у реплики, которая легла во вход задачи и ждёт там. Ведущей сессии у
// задачи нет ни одной, и забрать безадресную строку вправе только та сессия,
// что задачу ведёт: пузырь называет очередь. Слова эти сервер говорит и сам, а
// тут они запасные, на случай ответа без причины.
function taskQueueWhy(task) {
  return "в очереди задачи" + (task ? " " + task : "");
}

// Заходов подъёма сессии первой репликой: панель поднимает её сама и второй
// раз, когда клиент умер на входе. Третьего захода нет, иначе умирающий
// клиент крутил бы подъёмы без конца.
const CHAT_LIFT_TRIES = 2;

// Слова у реплики, которую увёз с собой умерший клиент подъёма. Запасные: свою
// причину смерти панель читает памятью чата (chatDeadOf).
const CHAT_LIFT_DEAD_WHY = "сессия подъёма умерла дважды подряд";

function echoWrite(project, addr, list) {
  try {
    // Переживают выгрузку панели не только неушедшие: held ждёт эха из
    // транскрипта, wait это отправка в полёте, sent ушла и ждёт своего эха,
    // и все обязаны стоять в ленте после перерисовки, пока эхо их не сняло
    // (первая реплика нового чата пропадала с экрана ровно из-за того, что
    // жил только bad). Sent жил в персисте ради переезда панели к родившемуся
    // разговору: без него реплика в чат с умершей сессией пропадала с экрана
    // на всё ожидание транскрипта.
    const keep = list.filter((m) => m.state === "bad" || m.state === "held" || m.state === "wait" || m.state === "sent")
      .map((m) => ({ text: m.text, wire: m.wire, wireReady: m.wireReady,
        clips: (m.clips || []).map(clipLean), effortSnapshot: m.effortSnapshot,
        born: m.born, state: m.state, scenario: m.scenario, proposal: m.proposal, selection: m.selection, launch: m.launch, unknown: m.unknown,
        why: m.why || "", tmux: m.tmux || "", id: m.id || "",
        queue: Boolean(m.queue), refused: Boolean(m.refused), task: m.task || "",
        appMessageID: m.appMessageID || "", since: m.since || m.born }));
    if (keep.length) {
      localStorage.setItem(ECHO_KEY + project + "/" + addr, JSON.stringify(keep));
    } else {
      localStorage.removeItem(ECHO_KEY + project + "/" + addr);
    }
  } catch (err) {
    return;
  }
}

function chatDraftMove(project, from, to) {
  const fromKey = chatDraftKey(project, from);
  const open = chatDraftOwners.get(fromKey);
  const draft = open || chatDraftOwner({ project, addr: from });
  chatDraftOwners.delete(fromKey);
  // Пришивание может найти тот же sid несколькими опросами. Пустой ключ
  // предыдущего переезда не должен сменить владельца ещё раз.
  if (!open && !draft.text && !draft.height && !draft.clips.length) return;

  const dest = chatDraftOwner({ project, addr: to });
  draft.text = dest.text || draft.text;
  draft.height = dest.height || draft.height;
  if (dest.clips.length) draft.clips = dest.clips;
  draft.addr = to;
  draft.key = dest.key;
  draft.blank = "";
  chatDraftOwners.set(draft.key, draft);
  chatDraftStore(draft);
  chatDraftStore({ key: fromKey, text: "", height: 0, clips: [] });
  if (chatDraftView?.draft === draft) chatDraftView.moving();
}

// Переезд при пришивании переносит черновик и исходящие реплики. Пузырь
// первой реплики остаётся в ленте до её прихода из транскрипта.
function chatMove(project, from, to) {
  if (!from || !to || from === to) return;
  chatDraftMove(project, from, to);
  for (const slot of chatPool.values()) {
    if (slot.st?.addr === from && slot.st.project === project) slot.moved = true;
  }
  // Привязанный к задаче выбор и в новом разговоре берётся по ID задачи.
  if (!chatIsTask(from) && !chatNewTask(from)) {
    const effort = chatEffortSnapshot(project, from);
    if (effort.value) {
      if (!chatEffortOf(project, to)) chatEffortStore(project, to, effort);
      chatEffortSet(project, from, "");
    }
  }
  try {
    const key = ECHO_KEY + project + "/";
    const raw = localStorage.getItem(key + from);
    if (raw) {
      let add = [];
      let was = [];
      try { add = JSON.parse(raw); } catch (err) { add = []; }
      try { was = JSON.parse(localStorage.getItem(key + to) || "[]"); } catch (err) { was = []; }
      const list = (Array.isArray(was) ? was : []).concat(Array.isArray(add) ? add : []);
      if (list.length) localStorage.setItem(key + to, JSON.stringify(list));
    }
    localStorage.removeItem(key + from);
  } catch (err) {
    return;
  }
}

// Разбор дверного ключа при открытии двери с родившимся разговором (DK-1379).
// Очередь исходящих прежде жила ключом двери, и застрявшая реплика показывалась
// над любым разговором, в который дверь разрешится при открытии. Теперь очередь
// живёт ключом разговора, а записи, оставшиеся в дверном ключе со старых времён
// или с дороги без адресата (вход ждущей задачи), разбираются здесь, записью на
// запись: узнанная общим с пришиванием набором ключей (chatSewMatch)
// переезжает в ключ своего разговора, неузнанная снимается показом один раз.
// Узнать её адресата
// нечем, а молча оставить в дверном ключе нельзя: ключ этот больше никто не
// читает, и реплика зависла бы в памяти браузера навсегда. Возврат это записи
// на показ один раз, панель сама решает, что с ними делать.
function echoSweep(project, door, chats) {
  const rest = [];
  try {
    const key = ECHO_KEY + project + "/";
    for (const rec of echoRead(project, door)) {
      const hit = chatSewMatch(rec, chats);
      if (!hit) {
        // Показ один раз честен и словами: реплика не ушедшая и не ждущая
        // больше ничего, разговор её не найден, и через эту панель она
        // снимается с двери совсем.
        if (rec.state === "wait" || rec.state === "bad") {
          rest.push(Object.assign({}, rec, { state: "held",
            why: "осталась от прежнего адреса двери, разговор не найден" }));
        } else rest.push(rec);
        continue;
      }
      echoWrite(project, hit.id, echoRead(project, hit.id).concat(rec));
    }
    localStorage.removeItem(key + door);
  } catch (err) {
    // Хранилище закрыто или битое: разбор повторится при следующем открытии
    // двери, показывать пустоту вместо панели из-за него не стоит.
  }
  return rest;
}

function echoMatches(item, message) {
  if (message.appMessageID || item.app?.method === "devkit/appTaskMessage") {
    return Boolean(message.appMessageID) &&
      item.app?.method === "devkit/appTaskMessage" && item.app?.item?.id === message.appMessageID;
  }
  const clips = message.clips || [];
  const shots = item.shots || [];
  const frags = item.frags || [];
  if (clips.length || shots.length || frags.length) {
    if (!message.wireReady) return false;
    const wire = sayNorm(message.wire);
    if (wire && (clips.length || wire !== sayNorm(message.text)) && sayNorm(item.wire).endsWith(wire)) return true;
    const pathsMatch = (kind, paths) => {
      const expected = clips.filter((clip) => clip.kind === kind).map((clip) => clip.path);
      return expected.length === paths.length && expected.every((path, i) => path && path === paths[i]);
    };
    if (!pathsMatch("image", shots) || !pathsMatch("frag", frags)) return false;
    const prefix = attachPrefix(clips);
    // У запуска работы к реплике добавлен заказ конвейера. Сервер называет
    // полный провод запуска, а история tmux хранит его слова без префиксов.
    const sent = prefix && message.wire.startsWith(prefix) ? message.wire.slice(prefix.length) : message.text;
    const shown = sayNorm(item.text);
    return shown === sayNorm(message.text) || shown === sayNorm(sent);
  }
  if (message.selection) {
    return sameSay(item.wire || item.text, message.wire) ||
      sameSelection(item.selection, message.selection) && item.text === message.text;
  }
  return sameSay(item.wire || item.text, message.wire) ||
    !item.selection && sameSay(item.text, message.text);
}

// once это записи, снятые с дверного ключа разбором echoSweep: показываются
// один раз, в персист не встают и не дожимаются (DK-1379).
function makeEcho(project, box, feedBox, addr, resend, once) {
  // Ключ у местной реплики свой и сквозной: sync рисует ленту по ключам, и
  // без устойчивого ключа пузырь пересобирался бы на каждой перерисовке.
  let seq = 0;
  const mine = [];
  // Записи ленты, которыми уже снят чей-то пузырь: сверка идёт на каждой
  // перерисовке, и без памяти вторая одинаковая реплика снималась бы копией
  // первой.
  const claimed = new Set();
  let receiptHistory = null;
  // Простой реплики переживает её попытки: дожим снимает запись и заводит
  // новую с тем же ключом, а порог снятия считается с первой попытки, и без
  // карты ключ -> время он обнулялся бы каждым дожимом.
  const sinceOf = new Map();
  const save = () => {
    if (!addr) return;
    // Панель после ушедшей реплики сменила адрес: писать в персист старого
    // адреса значило бы воскресить пузыри, которые chatMove уже перевёз к
    // родившемуся разговору.
    if (stopped) return;
    echoWrite(project, addr, mine.filter((m) => !m.once));
  };

  // Заглушка ленты и своя реплика на экране не уживаются: лента пустого чата
  // просит написать первую реплику, и стоять эта просьба поверх уже отправленной
  // реплики не должна. Человек читал такой экран как потерю: «сообщение просто
  // улетает в никуда» (замечание пользователя), хотя пузырь стоял тут же, под
  // просьбой его написать. Снятая заглушка помнится и возвращается, если
  // отправленное отменили и ленты так и нет.
  let saidHole = null;
  const feedSay = () => {
    if (!feedBox) return;
    const kids = feedBox.children ? [...feedBox.children] : [];
    if (mine.length) {
      if (saidHole) return;
      const at = kids.find((k) => String(k.className || "").split(" ").includes("empty"));
      if (at) {
        saidHole = at;
        at.remove();
      }
      return;
    }
    if (saidHole && !kids.length) {
      feedBox.append(saidHole);
      saidHole = null;
    }
  };

  const draw = () => {
    box.replaceChildren();
    feedSay();
    // Свои пузыри рисуются мимо ленты, а ссылки в них те же самые: проект
    // называется тут, потому что рисовать их могут и до первой отрисовки ленты.
    chatFeedIn(project);
    for (const m of mine) {
      // Состояние доставки стоит иконкой с коротким словом, а длинная причина
      // уходит подсказкой подписи: реплика человека остаётся чистым текстом
      // (DK-1328). Реплика в очереди (вход задачи, очередь харнеса или
      // клиента) зовётся очередью, недоставленная называет причину в подсказке.
      const confirmation = proposalConfirmation(m);
      let mark, why = "";
      if (m.state === "held" && m.queue) {
        mark = stateMark("wait", "в очереди");
        why = m.why || "";
      } else if (confirmation && m.why === ECHO_LOST_WHY && (m.state === "held" || m.state === "bad")) {
        mark = stateMark("fail", "доставка не подтверждена");
      } else if (m.state === "held") {
        mark = stateMark("fail", m.unknown ? "доставка не подтверждена" : "не доставлено");
        why = m.why || "агенту её не отдали";
      } else if (m.state === "bad") {
        mark = stateMark("fail", stopped ? "не ушло" : "не ушло, дожимаю");
        why = m.why || "";
      } else if (m.state === "sent") {
        mark = stateMark("done", "доставлено");
      } else {
        mark = stateMark("wait", "отправляется...");
      }
      // Исход руками у застрявшей реплики: кнопки повтора и отмены в пузыре
      // нет по-прежнему (DK-1011, дожим это дело дашборда), но у реплики,
      // стоящей недоставленной дольше порога простоя, дожим уже не обещает
      // доставки, и снять её руками становится честнее, чем держать вечно
      // (DK-1379, решение человека). Кнопка видна всегда, а не по наведению:
      // застрявшую реплику снимают и с телефона.
      let off = null;
      if ((m.state === "bad" || m.state === "held") &&
          Date.now() - (m.since || m.born || 0) >= ECHO_STUCK_MS) {
        off = el("button", "foldcp mdrop", "Снять");
        off.title = "убрать реплику из панели: дожим её уже не закончит";
        off.setAttribute("aria-label", off.title);
        off.addEventListener("click", (ev) => {
          ev.stopPropagation();
          drop(m);
        });
      }
      const text = confirmation ? "Подтверждение разбора" : selectionWords(m.text, m.selection);
      const wrap = chatBubble("вы", text, m.sel ? "с выделением" : "", why, null, mark, off);
      wrap.classList.add("m-local", "m-" + m.state);
      if (((m.state === "held" && !m.queue) || m.state === "bad") && why) wrap.append(el("div", "mwhy", why));
      if (m.sel) wrap.append(selFold(m.sel.file, m.sel.text));
      for (const c of m.clips || []) {
        if (c.kind === "image" && c.path) wrap.append(shotThumb(shotURL(c.path), c.name || "снимок"));
        else if (c.kind === "frag" && c.path) wrap.append(fragFold(c.path));
      }
      // Местный пузырь встаёт в ту же разметку строки ленты, что и запись из
      // транскрипта: без обёртки frow он рисовался без левой колонки с нитью и
      // кружком, и по приходе эха реплика прыгала вправо на ширину этой колонки.
      // Метка gtop та же, что у реплики человека в ленте: без неё нить
      // начиналась с верха контейнера, обрубком в воздухе над точкой
      // (замечание пользователя по снимку нового чата).
      box.append(feedRow(wrap, { role: "user" }, null, "gtop"));
    }
    // Лента доезжает до своей реплики: человек нажал отправку и обязан увидеть,
    // что она встала.
    if (feedBox) feedBox.scrollTop = feedBox.scrollHeight;
    armStuck();
  };

  const drop = (m) => {
    const at = mine.indexOf(m);
    if (at >= 0) mine.splice(at, 1);
    save();
    draw();
  };

  // Порог простоя наступает сам, без нажатий, и единственный ждущий таймер
  // доводит кнопку снятия до экрана: без него кнопка у реплики, ставшей
  // недоставленной ровно на порог, ждала бы первой попавшейся перерисовки.
  let stuckTimer = 0;
  const armStuck = () => {
    if (stuckTimer) return;
    let next = 0;
    for (const m of mine) {
      if (m.state !== "bad" && m.state !== "held") continue;
      const left = (m.since || m.born || 0) + ECHO_STUCK_MS - Date.now();
      if (left > 0 && (!next || left < next)) next = left;
    }
    if (!next) return;
    stuckTimer = setTimeout(() => { stuckTimer = 0; draw(); }, next);
  };

  // Автодожим: пока в списке есть неушедшее, панель пробует отправку снова по
  // растущей паузе и без неё по событию online. Заход один, повторные вызовы
  // он проглатывает: два дожима подряд слали бы один и тот же текст дважды.
  let timer = null;
  let wait = ECHO_FIRST;
  let stopped = false;
  const pump = () => {
    if (stopped) return;
    const bad = mine.filter((m) => m.state === "bad");
    if (!bad.length) return;
    for (const m of bad) {
      const again = m.retry || resend;
      if (!again) continue;
      // Показ один раз не дожимается: реплика снята со старого адреса двери,
      // адресата у неё нет, и слать её в открытый разговор значило бы
      // доставить её туда, где её никто не ждал.
      if (m.once) continue;
      // Пока попытка не разрешилась, второй её не заводится: неразрешённая
      // отправка это не отказ, и слать поверх неё значило бы множить копии на
      // ровном месте. Ключ записи едет в повтор, чтобы сервер узнал в нём ту же
      // реплику, а не следующую.
      if (m.flying) continue;
      drop(m);
      again(m);
    }
  };
  const plan = () => {
    if (stopped || timer) return;
    timer = setTimeout(() => { timer = null; pump(); }, wait);
    wait = Math.min(wait * 2, ECHO_MAX);
  };
  // Вернувшаяся сеть это повод не ждать отсчёта: телефон вышел из метро, и
  // реплика уходит сразу.
  const wake = () => {
    if (stopped) return;
    wait = ECHO_FIRST;
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    pump();
  };
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("online", wake);
  }

  // Судьба восстановленного «отправляется» решается сроком от времени
  // отправки из персиста, а не таймером в памяти той перерисовки, где была
  // отправка: человек уходит с панели и возвращается, а причина обязана
  // появиться те же 60 секунд спустя (замечание пользователя «чат зависает и
  // ничего не происходит»). Молодой пузырь остаётся ждать свой остаток срока.
  const flips = [];
  const ripen = (m) => {
    const left = (m.born || 0) + ECHO_WAIT_MS - Date.now();
    const flip = () => {
      // Отправка (wait) и доставленное без эха (sent) зреют одинаково: нет
      // эха и через срок, значит, судьба реплики неизвестна, и человек
      // читает это словами причины. Прежде sent снимался вслепую десятью
      // секундами позже и из персиста исчезал: переезд панели к родившемуся
      // разговору оставлял ленту пустой до приезда транскрипта.
      if (!mine.includes(m) || (m.state !== "wait" && m.state !== "sent")) return;
      m.state = "held";
      m.why = chatIsNew(addr) ? CHAT_WAIT_WHY : ECHO_LOST_WHY;
      if (proposalConfirmation(m)) m.unknown = true;
      save();
      draw();
      if (out.onHeld) out.onHeld();
    };
    // Даже созревший пузырь переворачивается отложенно: синхронный вызов
    // прошёл бы до сборки out, на чей хук onHeld опирается сам переворот.
    flips.push(setTimeout(flip, Math.max(0, left)));
  };

  // Неушедшее с прошлого захода: перезагрузка страницы больше не теряет
  // набранное. Выделение живёт одним заходом, а вложения уехали на сервер
  // раньше реплики и стоят в её проводе: повтор едет тем же проводом, и файлы
  // второй раз не кладутся.
  if (addr) {
    const restored = echoRead(project, addr);
    for (const rec of restored) {
      // До DK-1815 успешное подтверждение ждало скрытого эха. Полный провод
      // записывался только после ответа ручки и подтверждает доставку.
      if (proposalConfirmation(rec) && rec.wire.startsWith("Ответ панели обработан taskctl: ")) continue;
      seq += 1;
      sinceOf.set(rec.id, rec.since);
      mine.push({ ...rec, key: "local-" + seq });
    }
    if (mine.length !== restored.length) save();
    // echoSweep возвращает нераспознанные записи со старого адреса для
    // показа до следующей пересборки. Сверка может снять такую запись
    // раньше по совпадению ID или текста.
    // Сверка не снимает записи с явным отказом.
    for (const rec of once || []) {
      seq += 1;
      mine.push({ ...rec, key: "local-" + seq, once: true });
    }
    if (mine.length) {
      draw();
      // Дожим только неушедшему: held ждёт эха или руки человека, и слать его
      // самим значило бы дублировать реплику, которую клиент уже держит.
      if (mine.some((m) => m.state === "bad" && !m.once)) plan();
      for (const m of mine) {
        if (m.state === "wait" || m.state === "sent") ripen(m);
      }
    }
  }

  const out = {
    // Перерисовка по требованию. Зовёт её сборка панели после того, как
    // напишет ленте её слова: заглушка встаёт последней и накрыла бы уже
    // стоящие пузыри, а вкладка, поднятая заново, застаёт ровно этот порядок.
    redraw() {
      draw();
    },
    message(id) {
      return mine.find(m => m.id === id);
    },
    restoreReceipts(read, confirmed) {
      // Только восстановленная отправка с прежним ключом. Ручка читает
      // очередь и не отправляет реплику повторно.
      const waiting = mine.filter((m) => {
        const unconfirmed = m.state === "wait" || (m.state === "held" && m.why === ECHO_LOST_WHY);
        return unconfirmed && m.persistedClaim && m.wireReady && !m.appMessageID && !m.once && !m.launch && !proposalConfirmation(m);
      });
      if (!waiting.length) return;
      const historyIDs = new Set();
      const missed = new Set();
      let historyVersion = 0;
      receiptHistory = (list) => {
        const size = historyIDs.size;
        for (const item of list) {
          if (item?.role === "user" && item.app?.method === "devkit/appTaskMessage" && item.app.item?.id) {
            historyIDs.add(item.app.item.id);
          }
        }
        if (historyIDs.size === size) return;
        historyVersion++;
        for (const reread of [...missed]) reread();
      };
      for (const m of waiting) {
        const probe = async (retry) => {
          missed.delete(reread);
          if (stopped || !mine.includes(m) || m.appMessageID) return;
          const version = historyVersion;
          let r;
          try { r = await read(m.id); } catch (err) { r = null; }
          if (stopped || !mine.includes(m) || m.appMessageID) return;
          const unavailable = !r || r.status >= 500;
          if (unavailable && retry) {
            flips.push(setTimeout(() => probe(false), ECHO_FIRST));
            return;
          }
          if (unavailable || r.status === 404) {
            // Новая запись могла прийти, пока ручка готовила ответ.
            if (historyVersion !== version) reread();
            else missed.add(reread);
            return;
          }
          if (!r.ok || !r.body.app_message_id) return;
          m.appMessageID = r.body.app_message_id;
          if (r.body.way === "queued") out.queued(m, r.body.message);
          else out.sent(m);
          confirmed(m, r.body);
        };
        const reread = () => probe(true);
        reread();
      }
    },
    // Уход с панели гасит дожим: вернувшийся человек поднимет его заново, а
    // два цикла на одну запись слали бы её дважды.
    stop() {
      stopped = true;
      if (timer) clearTimeout(timer);
      timer = null;
      if (stuckTimer) clearTimeout(stuckTimer);
      stuckTimer = 0;
      for (const t of flips) clearTimeout(t);
      flips.length = 0;
      if (typeof window !== "undefined" && window.removeEventListener) {
        window.removeEventListener("online", wake);
      }
    },
    // Пузырь встаёт до похода на сервер: отправка видна мгновенно.
    // wire это то, что ушло агенту (с префиксами вложений и выделения), и
    // сверка эха идёт по нему: в транскрипте лежит именно он. text это слова
    // человека, их и видно в пузыре, а вложения стоят при них своими блоками.
    add(text, retry, wire, sel, clips, id, scenario, proposal, selection, launch, effortSnapshot) {
      seq += 1;
      // Ключ записи держится за саму запись: повтор той же реплики едет с тем
      // же ключом, иначе сервер видит не повтор, а новую реплику. Простой
      // берётся от первой попытки с этим ключом: дожим это та же реплика, а не
      // новая, и порог снятия не должен обнуляться каждой попыткой.
      const key = id || msgKey();
      const m = { key: "local-" + seq, id: key, text, wire, wireReady: false, sel, clips,
        state: "wait", born: Date.now(), since: sinceOf.get(key) || Date.now(),
        retry, scenario, proposal, selection, launch, effortSnapshot };
      sinceOf.set(key, m.since);
      mine.push(m);
      if (proposalConfirmation(m)) ripen(m);
      // Запись сразу: перерисовка панели во время отправки съедала пузырь
      // вместе с текстом, и первая реплика нового чата пропадала с экрана.
      save();
      draw();
      return m;
    },
    // Записать собранный запрос до отправки: попытка продолжится с ним же
    // после перезагрузки или переезда к родившемуся sid.
    wire(m, wire) {
      if (!mine.includes(m)) return;
      m.wire = wire;
      m.wireReady = true;
      save();
    },
    // Ручка ответила удачей: реплика ушла, но эха из транскрипта ещё нет.
    // Снятия по слепому сроку больше нет: пузырь живёт до эха, а стареет тем
    // же сторожем, что и «отправляется», и тогда же получает причину. Вслепую
    // снятый пузырь исчезал из персиста, и переезд панели к родившемуся
    // разговору оставлял ленту без единой реплики до приезда транскрипта.
    sent(m) {
      if (!mine.includes(m)) return;
      wait = ECHO_FIRST;
      if (proposalConfirmation(m)) {
        drop(m);
        return;
      }
      m.state = "sent";
      save();
      draw();
      ripen(m);
    },
    bad(m, why) {
      if (!mine.includes(m)) return;
      m.state = "bad";
      if (why) m.why = why;
      save();
      draw();
      plan();
    },
    // Реплику взяли, а хода ей не дали: причина стоит в пузыре, дожима нет.
    // Автодожим тут только множил бы очередь у вставшего клиента. Панель
    // узнаёт о причине хуком onHeld и гасит свою плашку работы: агент не
    // работает, и мигать о работе поверх причины значило бы врать.
    held(m, why, task, unknown) {
      if (!mine.includes(m)) return;
      m.state = "held";
      m.why = why;
      m.unknown = Boolean(unknown);
      m.queue = false;
      // Задача едет в персист вместе с пузырём: перезагрузка страницы не
      // должна уносить память о том, где реплика лежит.
      if (task !== undefined) m.task = task || "";
      save();
      draw();
      if (out.onHeld) out.onHeld();
    },
    refused(m, why, unknown = false) {
      if (!mine.includes(m)) return;
      m.refused = true;
      out.held(m, why, undefined, unknown);
    },
    // Реплика доехала до очереди, которую разберут без человека: вход задачи,
    // очередь харнеса на сбросе подписки, очередь вставшего клиента. Пузырь
    // называет очередь одной строкой и стоит, пока эхо из транскрипта его не
    // снимет. Дожима тут нет: реплика уже лежит, и второй копии не нужно.
    queued(m, why, task) {
      if (!mine.includes(m)) return;
      m.state = "held";
      m.why = why;
      m.queue = true;
      if (task !== undefined) m.task = task || "";
      save();
      draw();
      if (out.onHeld) out.onHeld();
    },
    // Есть ли реплики в полёте: по ним панель нового чата держит плашку о
    // подъёме сессии после перерисовки.
    waiting() {
      return mine.some((m) => m.state === "wait");
    },
    // Реплика подняла сессию: имя tmux едет в персист сразу, как его назвал
    // сервер. Без этого закрытая до пришивания вкладка теряла дорогу к
    // родившемуся диалогу, и панель на адресе new молчала вечно.
    mark(m, tmux) {
      if (!mine.includes(m) || !tmux) return;
      m.tmux = tmux;
      save();
    },
    // Имена tmux у реплик, ждущих пришивания: по ним панель нового адреса
    // опрашивает реестр, пока человек стоит на ней.
    raised() {
      const names = [];
      for (const m of mine) {
        if ((m.state === "wait" || m.state === "held") && m.tmux && !names.includes(m.tmux)) {
          names.push(m.tmux);
        }
      }
      return names;
    },
    // Сверяется всё показанное окно ленты: нужная запись может стоять
    // выше более новых ходов инструмента.
    // Пузырь с явным отказом сохраняет причину.
    // Рабочий Codex сверяет ID из квитанции с записью в ленте.
    // Без ID сверяется исходный текст отправки. Показанный текст может
    // отличаться из-за разметки.
    reconcile(list) {
      if (!mine.length || !list || !list.length) return;
      if (receiptHistory) receiptHistory(list);
      let went = false;
      for (const m of mine.slice()) {
        if (m.refused) continue;
        // Одна запись ленты снимает не больше одного пузыря: две одинаковые
        // реплики подряд это две реплики, а не дубль.
        const hit = list.find((it) => it && it.role === "user" && !it.who &&
          !claimed.has(itemKey(it)) && echoMatches(it, m));
        if (!hit) continue;
        claimed.add(itemKey(hit));
        const at = mine.indexOf(m);
        if (at >= 0) mine.splice(at, 1);
        went = true;
      }
      if (!went) return;
      save();
      draw();
    },
    // Эхо одной записи: тот же разбор, что и у сверки со всей лентой.
    saw(item) {
      out.reconcile([item]);
    },
    // Чистка снимает пузыри с экрана, но не из памяти браузера: неушедшее
    // ждёт там возвращения человека в этот же разговор.
    clear() {
      mine.length = 0;
      draw();
    },
    pump,
  };
  return out;
}

// Срок, после которого «отправляется» и «доставлено» без эха получает
// причину: столько же длится быстрая фаза опроса реестра в chatWait (40
// заходов по полторы секунды), и оба ожидания кончаются одним словом.
const ECHO_WAIT_MS = 60000;

// Порог простоя, после которого у недоставленной реплики появляется кнопка
// снятия: дожим работает шагами до минуты, и за минуту безуспешных попыток
// реплика уже стояла несколько заходов дожима подряд. Раньше кнопки в пузыре
// не было вовсе (DK-1011), но у безнадёжной реплики дожим не кончается сам, и
// снять её руками стало честнее, чем держать вечно (DK-1379, решение человека).
const ECHO_STUCK_MS = 60000;

// Архив меняет только читаемый отрезок. Адрес новой реплики остаётся
// адресом цели, а лента витка читает транскрипт без живого потока.
function goalChatArchive(project, wrap, segments, feed) {
  const tabs = el("div", "chat-archive-tabs");
  const history = el("button", "btn btn-sm", "История витков");
  const compose = el("button", "btn btn-sm", "Новый разговор");
  const select = el("select", "btn btn-sm");
  select.setAttribute("aria-label", "Виток цели");
  segments.forEach((seg, i) => {
    const opt = el("option", "", (i + 1) + ". " + seg.since.replace("T", " "));
    opt.value = String(i);
    select.append(opt);
  });
  select.value = String(segments.length - 1);
  const archive = el("div", "msgs chatfeed chat-archive-feed");
  tabs.append(history, compose, select);
  wrap.append(tabs, archive);
  let reading = [];
  let shown = true;
  let seekLatest = true;
  const stop = () => {
    for (const fn of reading) fn();
    reading = [];
    if (chatFeedBox === archive) chatFeedBox = null;
  };
  const read = () => {
    stop();
    chatFeedBox = archive;
    const i = Number(select.value);
    // Назначение появляется до транскрипта. При открытии выбираем последний
    // отрезок с репликами, а выбранный человеком отрезок читаем по его дате.
    const earlier = seekLatest && i > 0 ? () => {
      select.value = String(i - 1);
      read();
    } : null;
    wireChatFeed(project, archive, segments[i].chat, null, () => { seekLatest = false; }, false, null, {
      live: reading,
      readonly: true,
      onEmpty: earlier,
      empty: "В этом витке пока нет реплик",
    }).catch(console.error);
  };
  const show = (open) => {
    shown = open;
    history.setAttribute("aria-pressed", String(open));
    compose.setAttribute("aria-pressed", String(!open));
    select.hidden = !open || segments.length < 2;
    archive.hidden = !open;
    wrap.classList.toggle("chat-archive-open", open);
  };
  history.addEventListener("click", () => {
    if (shown) return;
    show(true);
    read();
  });
  compose.addEventListener("click", () => {
    if (!shown) return;
    stop();
    show(false);
    chatFeedBox = feed;
    wrap.querySelector("textarea")?.focus();
  });
  select.addEventListener("change", () => {
    seekLatest = false;
    read();
  });
  show(true);
  return () => {
    chatLive.push(stop);
    if (shown) read();
  };
}

// Тело окна: лента, свои неотражённые реплики, подпись про доставку, индикатор
// работы и поле ввода.
function chatPanel(project, st, ringWorking) {
  const appChat = Boolean(st.sid && st.entry?.protocol);
  const wrap = el("div", "chatwrap" + (appChat ? " app-chat" : ""));
  const way = chatWay(st);
  const feed = el("div", "msgs chatfeed");
  const armArchive = st.archive?.length ? goalChatArchive(project, wrap, st.archive, feed) : null;
  // Свои реплики, ещё не вернувшиеся из транскрипта, стоят в скролле ленты,
  // следом за транскриптом: они и есть её продолжение, просто эха у них пока
  // нет. Прежде контейнер стоял вне скролла, длинный разговор уносил пузырь из
  // поля зрения, и с ним терялось знание о недоставленной реплике (DK-1379).
  const pend = el("div", "msgs mlocal");
  feed.append(pend);
  wrap.append(feed);
  // Очередь своих реплик поднимает arm() внизу: она же поднимает её заново,
  // когда человек возвращается в этот разговор. Отправка и лента берут echo
  // по ссылке в момент нажатия, поэтому переподнятая очередь доезжает до них
  // сама.
  let echo = null;
  let shownFeed = [];
  // Разговор с идущей оболочкой цикла держит свою очередь исходящих над ручкой
  // цели: реплика ложится строкой во «Входящие», и под лентой видно, лежит она,
  // доставлена ли витку и прочитана ли (DK-287). Правка DK-397 снимала вызов
  // очереди вместе со старой панелью, и реплика из чата цели уезжала в сессию
  // витка, мимо «Входящих» (DK-938).
  let goalOut = null;
  if (way.kind === "goal") {
    const inbox = el("div", "msgs mlocal");
    wrap.append(inbox);
    // Плашки над полем ввода тут больше нет ни в одном виде: про отправку
    // человек читал её на каждой цели заново и закрывал крестиком. Стоящий
    // цикл от этого не прячется: сама реплика подписана «ждёт витка»,
    // уведомление о стопе несёт кнопку подъёма, а запустить виток можно из
    // строки доски (след DK-319).
    goalOut = makeOutbox(st.project, st.goal, inbox, goalMessageURL(st.project, st.goal));
    chatLive.push(goalOut.stop);
    goalOut.draw();
    goalOut.load().catch(console.error);
    goalOut.pump().catch(console.error);
  }

  // Экран выбора основного чата (DK-1432): кандидаты с датами, последними
  // репликами и признаками работы, действия «Сделать основным» и «Начать
  // новый основной чат». После действия панель собирается заново: адрес
  // записи тот же, а носитель уже назван строкой журнала.
  if (way.kind === "choice" && st.task && st.choice) {
    const chatChoiceURL = (tail) => "/api/projects/" + encodeURIComponent(project) +
      "/tasks/" + encodeURIComponent(st.task) + "/chat/" + tail;
    const note = el("div", "cnote idle");
    note.append(el("span", "", way.why));
    const fresh = el("button", "btn btn-sm btn-acc", "Начать новый основной чат");
    fresh.addEventListener("click", async () => {
      fresh.disabled = true;
      try {
        const r = await api(chatChoiceURL("new"), { method: "POST", body: {} });
        if (!r.ok) sayResult(r.body.error || "новый основной чат не завёлся", true);
      } finally {
        fresh.disabled = false;
        chatPool.delete(chatOpen);
        await repaintChat();
      }
    });
    note.append(fresh);
    wrap.append(note);
    const cands = st.choice.candidates || [];
    if (cands.length) {
      const list = el("div", "migcands");
      for (const cand of cands) {
        const row = el("div", "migcand");
        const meta = [(cand.date || "").replace("T", " "),
          cand.proof ? cand.proof.join(", ") : ""];
        if (cand.shared) meta.push("общий");
        if (cand.feed) meta.push(cand.feed);
        row.append(el("span", "migcand-meta", meta.filter(Boolean).join(", ")));
        row.append(el("span", "migcand-last", cand.last || cand.key));
        // Общий разговор и разговор без ленты выбором не становятся: первым
        // записям поднимаются свои чаты, вторым нечего открывать.
        if (!cand.shared && !cand.feed) {
          const take = el("button", "btn btn-sm", "Сделать основным");
          take.addEventListener("click", async () => {
            take.disabled = true;
            try {
              const r = await api(chatChoiceURL("bind"), { method: "POST", body: { chat: cand.key } });
              if (!r.ok) sayResult(r.body.error || "выбор не записался", true);
            } finally {
              take.disabled = false;
              chatPool.delete(chatOpen);
              await repaintChat();
            }
          });
          row.append(take);
        }
        list.append(row);
      }
      wrap.append(list);
    }
  }
  if (way.why) {
    const note = el("div", "cnote" + (way.off ? " idle" : ""));
    note.append(el("span", "", way.why));
    wrap.append(note);
  }
  const composer = appChat ? el("div", "chat-composer") : wrap;
  // Служебных ручек записи в чате нет: решение цели задачам и строку
  // диспетчеру цели несут ручки /goals/<ID>/decide и /tasks/<ID>/relay без
  // поверхности в разговоре, и поле ввода у чата одно (DK-1484, инвариант
  // поверхности чата в docs/ARCHITECTURE.md).
  const busy = makeBusy(project, appChat ? composer : wrap, appChat ? ringWorking : null);
  // Клин лечится сам и молча. Плашки над полем ввода тут больше нет: разговор
  // должен просто работать, а постфактум в ленте остаётся одна спокойная
  // строка, которую пишет сервер (решение пользователя).
  if (st.entry && st.entry.heal) healWedge(project, st, busy).catch(console.error);
  // Разлогин не лечится сам: сперва человеку надо войти на машине, и до этого
  // перезапуск поднял бы такого же разлогиненного клиента. Состояние стоит
  // плашкой над полем ввода, а второй шаг починки лежит на её кнопке.
  const bye = loginTalk(project, st, busy);
  bye.box.hidden = !(st.entry && (st.entry.login || st.entry.design));
  // Блок стоит там же, где стоят свои реплики. Под лентой, над полем ввода,
  // тем же узлом сообщений и тем же пузырём: это продолжение разговора, а не
  // щиток при нём.
  wrap.append(bye.box);
  // Вопрос клиента кнопками: поднятый в незнакомом каталоге клиент встаёт на
  // вопросе о доверии, а следом на вопросе про внешние импорты правил, и до
  // ответа не делает ни хода. Человек этих вопросов не видел вовсе: лента
  // пустая, реплика висит недоставленной, а ответить можно было только руками
  // в tmux (замечание пользователя: «не хочу каждый раз чинить что-то через
  // тебя»). Блок стоит над полем ввода и обновляется опросом, пока панель
  // открыта.
  // Тем же блоком приходит вопрос агента: заход спросил человека инструментом
  // ожидания и стоит, пока ответа нет. Прежде такой вопрос стоял плашкой без
  // кнопок, а свой собственный не показывался вовсе (DK-652).
  const askBox = el("div", "cask");
  askBox.hidden = true;
  wrap.append(askBox);
  // Вопрос агента блоком не приходит: он стоит текстом в ленте, а панель по
  // признаку ожидания вешает галочки при строках вариантов (DK-864). Тут
  // помнится, ждут ли ответа и что галочки уже дописали в поле ввода: строку
  // ответа надо не только собрать, но и убрать со снятой отметки.
  const askPick = Object.assign({ on: false, put: "", ask: null }, askPickRead(st.addr));
  askPick.addr = st.addr;

  const box = el("div", "cbox");
  // Поле ввода тянется за верхний край, а не за нижний: снизу у него кнопка
  // отправки, и родной уголок стоял поверх неё, а расти полю надо вверх, в
  // сторону ленты. Прошлая попытка переворачивала коробку и поле встречными
  // отражениями, и они складывались в тождество, то есть не делали ничего
  // (замечание 3 седьмого круга POC). Родного способа переставить уголок в CSS
  // нет вовсе, поэтому он погашен, а сверху стоит своя полоса хвата.
  const grip = el("div", "tagrip");
  grip.setAttribute("role", "separator");
  grip.setAttribute("aria-label", "Высота поля ввода");
  const ta = el("textarea", "csay");
  // Поле ввода последней собранной панели: по нему ставится курсор у только что
  // заведённого разговора. Панель пересобирается целиком на каждом открытии, и
  // держать узел где-то ещё незачем.
  chatSayNode = ta;
  // Запертое поле называет свою причину одной строкой. Прежде тут стояло «чат
  // идёт в vscode, пишите там»: отдельного случая окон vscode в разборе давно
  // нет, и запертым полем кончается протухший адрес, куда писать некуда вовсе,
  // так что подсказка отправляла человека в другой редактор ни за чем
  // (замечание пользователя).
  ta.placeholder = way.off ? (way.hint || "писать сюда некуда") : "Написать агенту...";
  ta.disabled = Boolean(way.off);
  ta.setAttribute("aria-label", "Реплика в чат");
  // Вопрос строки, его источник и адрес ответа висят подсказкой на самом поле:
  // строки состояния под заголовком больше нет, а знать, куда уедет реплика,
  // человеку надо ровно тут.
  const waitTip = waitChatTip(st, st.wait);
  if (waitTip) {
    ta.title = waitTip;
    ta.setAttribute("aria-label", "Реплика в чат. " + waitTip);
  }
  let draft = chatDraftOwner(st);
  ta.value = draft.text;
  const grow = chatInputSize(wrap, ta, draft.height);
  wireTaGrip(grip, ta, (h) => {
    draft.height = h;
    draft.heightRevision += 1;
    grow.minimum(h);
    chatDraftStore(draft);
  }, grow.limit);
  grow.resize();
  let draftTimer = null;
  const draftPush = () => {
    if (draft.blank && !draft.discarded) chatDraftPush(project, draft.blank, draft.text, draft.clips.map(clipLean));
  };
  const flushDraft = () => {
    clearTimeout(draftTimer);
    draftTimer = null;
    draftPush();
  };
  const keepText = () => {
    draft.text = ta.value;
    chatDraftStore(draft);
    if (draft.blank) {
      clearTimeout(draftTimer);
      draftTimer = setTimeout(flushDraft, CHAT_DRAFT_WAIT);
    }
  };
  ta.addEventListener("input", () => {
    draft.revision += 1;
    grow.resize();
    askPickInput(askPick, ta.value);
    askPickSave(st.addr, askPick);
    keepText();
    recoverDraft.hidden = !chatDraftLegacy(draft);
  });
  const row = el("div", "crow");
  // Приложенное к реплике видно до отправки, а не только после: слева от края
  // формы стоят блоки вложений, первым выделение, вторым картинка (замечания
  // 3 и 4). Раньше человек нажимал «отправить» и только в ленте узнавал, уехало
  // ли выделение.
  const clips = el("div", "cclips");
  row.append(clips);
  let pinnedSel = null;
  // Места экрана, выбранные пикером: описатели, снятые в момент нажатия.
  let picks = [];
  const keepClips = (list) => {
    draft.clips = list;
    draft.revision += 1;
    chatDraftStore(draft);
    if (draft.blank) flushDraft();
    drawClips();
  };
  const recoverDraft = el("button", "cdbtn cdrecover", "Перенести старый черновик");
  recoverDraft.title = "Черновик сохранён без проекта. Перенести его в этот чат";
  const drawClips = () => {
    recoverDraft.hidden = !chatDraftLegacy(draft);
    clips.replaceChildren();
    if (pinnedSel) {
      const chip = el("div", "cclip");
      chip.append(el("b", "", "выделение"));
      chip.append(el("span", "", foldPeek(pinnedSel.text, 40)));
      const off = el("button", "cclipx");
      off.append(icon("close"));
      off.title = "Убрать выделение";
      off.addEventListener("click", () => { pinnedSel = null; drawClips(); });
      chip.append(off);
      clips.append(chip);
    }
    for (const pick of picks) {
      const chip = el("div", "cclip cpickchip");
      chip.append(el("b", "", "место"));
      chip.append(withFull(el("span", "", foldPeek(pickSay(pick), 40)), pickSay(pick)));
      const off = el("button", "cclipx");
      off.append(icon("close"));
      off.title = "Убрать место";
      off.setAttribute("aria-label", off.title);
      off.addEventListener("click", () => {
        picks = picks.filter((p) => p !== pick);
        drawClips();
      });
      chip.append(off);
      clips.append(chip);
    }
    for (const clip of draft.clips) {
      const chip = el("div", "cclip cfrag" + (clip.hi ? " hi" : ""));
      const off = el("button", "cclipx");
      if (clip.kind === "image") {
        const thumb = el("img", "cshot");
        // Не загрузившаяся картинка называет себя словами: значок битого
        // изображения от браузера человеку ничего не объясняет, и ровно на нём
        // спор о «кривой вставке» и стоял (замечание тринадцатого круга POC).
        thumb.addEventListener("error", () => {
          thumb.hidden = true;
          chip.append(el("span", "bad", "картинка не показалась"));
        });
        thumb.src = clip.data || (clip.path ? shotURL(clip.path, project) : "");
        thumb.addEventListener("click", () => {
          const src = clip.data || (clip.path ? shotURL(clip.path, project) : "");
          if (src) shotOpen(src, clip.name || "снимок");
        });
        chip.append(thumb);
        chip.append(el("span", "", clip.name || "снимок"));
        chip.classList.remove("cfrag");
        off.title = "Убрать картинку";
      } else {
        chip.append(el("b", "", "фрагмент"));
        chip.append(withFull(el("span", "", foldPeek(clip.text || clip.name || clip.path || "", 40)),
          clip.text || ""));
        // Фрагмент открывается просмотром с копированием, без правки: менять
        // его удалением и повторной вставкой.
        if (clip.text) {
          chip.addEventListener("click", () => { fragOpen(clip.text, clip.name); });
        } else if (clip.path) {
          chip.addEventListener("click", () => {
            fetchClip(clip.path).then((text) => { fragOpen(text, clip.name); }).catch(console.error);
          });
        }
        off.title = "Убрать фрагмент";
      }
      if (clip.bad) chip.append(el("span", "bad", "не ушло: " + clip.bad));
      else if (!clip.path && !clip.bad) chip.append(el("span", "", clip.busy ? "грузится" : "ждёт отправки"));
      off.setAttribute("aria-label", off.title);
      off.addEventListener("click", (ev) => {
        ev.stopPropagation();
        keepClips(draft.clips.filter((c) => c !== clip));
      });
      chip.append(off);
      clips.append(chip);
    }
  };
  // Пикер мест: кнопка включает выбор, наведение подсвечивает элемент рамкой,
  // нажатие кладёт его описатель в набор и гасится (иначе сработало бы само
  // место), Esc и повторное нажатие кнопки выходят.
  const pickBtn = el("button", "cdbtn");
  pickBtn.append(icon("i-pick"));
  let picking = false;
  let lit = null;
  const litOff = () => {
    if (lit && lit.classList) lit.classList.remove("pickhi");
    lit = null;
  };
  const pickOver = (ev) => {
    const node = ev && ev.target;
    if (!pickZone(node)) return;
    litOff();
    lit = node;
    if (node.classList) node.classList.add("pickhi");
  };
  const pickHit = (ev) => {
    const node = ev && ev.target;
    if (!pickZone(node)) return;
    // Нажатие гасится: человек показывает место, а не жмёт то, что под ним.
    if (ev.preventDefault) ev.preventDefault();
    if (ev.stopPropagation) ev.stopPropagation();
    picks = picks.concat([pickOf(node)]);
    drawClips();
  };
  const pickKey = (ev) => {
    if (ev && ev.key === "Escape") pickSet(false);
  };
  function pickSet(on) {
    picking = on;
    pickBtn.className = "cdbtn" + (on ? " on" : "");
    pickBtn.title = on
      ? "Выбор места на экране идёт: нажмите на элемент, Esc выходит"
      : "Показать место на экране: включить выбор";
    pickBtn.setAttribute("aria-label", pickBtn.title);
    if (on) {
      document.addEventListener("mouseover", pickOver);
      document.addEventListener("click", pickHit, true);
      document.addEventListener("keydown", pickKey);
      return;
    }
    litOff();
    document.removeEventListener("mouseover", pickOver);
    document.removeEventListener("click", pickHit, true);
    document.removeEventListener("keydown", pickKey);
  }
  pickSet(false);
  pickBtn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    pickSet(!picking);
  });
  chatLive.push(() => pickSet(false));

  // Выделение подхватывается, пока человек его держит: снял выделение и начал
  // печатать, значит оно уже не при чём.
  const catchSel = () => {
    const live = grabSelection();
    if (live) {
      pinnedSel = live;
      drawClips();
    }
  };
  // Возврат на разговор показывает то, что при нём приложено: черновик уже
  // вернулся в поле, картинка возвращается блоком.
  drawClips();
  // Старый черновик мог храниться под общим адресом без проекта.
  // Перенос открывает его только по явному действию в пустом поле.
  recoverDraft.addEventListener("click", () => {
    const legacy = chatDraftLegacy(draft);
    if (!legacy) {
      recoverDraft.hidden = true;
      return;
    }
    draft.clips = legacy.clips;
    draft.height = legacy.height;
    draft.heightRevision += 1;
    grow.minimum(legacy.height);
    ta.value = legacy.text;
    ta.dispatchEvent(new Event("input", { bubbles: true }));
    if (chatDraftRead(draft.key) === legacy.text &&
        chatDraftHeight(draft.key) === legacy.height &&
        JSON.stringify(chatClipsStoredRead(draft.key) || []) === JSON.stringify(legacy.clips)) {
      chatDraftStore({ key: draft.addr, text: "", height: 0, clips: [] });
    }
    drawClips();
  });
  row.append(recoverDraft, pickBtn);
  const startModels = way.kind === "unassigned"
    ? (st.models || []).filter(m => m.tier).map(m => m.run_model
      ? { ...m, model: m.run_model, replaces: [m.model, ...(m.replaces || [])] }
      : m)
    : null;
  row.append(modelPick(project, startModels ? { ...st, models: startModels } : st, () => draft.addr));
  // Неразобранные мысли записи разбираются прямо из её чата: вход в разговор
  // сам ходку не поднимает, а эта кнопка поднимает, не отходя от ленты
  // (DK-1564, утверждённая поправка). Под идущим разбором кнопки нет: работы
  // там уже идут, и тесный композер дорожает.
  if (st.draft && st.draft.groomed && (Number(st.draft.ideas_undecided) > 0 || st.draft.groom_error) && !st.grooming) {
    const more = barBtn("btn", st.draft.groom_error ? "Повторить разбор" : "Разобрать мысли", "i-play");
    more.addEventListener("click", () => {
      more.disabled = true;
      groomDraft(st.project, st.task, "", "", "", "", "")
        .catch(console.error)
        .finally(() => { paintChat(shownProject, route().chat, shownBoard, shownWorks); });
    });
    row.append(more);
  }
  if (st.task) {
    const go = el("button", "cgo");
    go.title = st.isGoal ? "Продолжить цель " + st.task : "Продолжить работу по " + st.task;
    go.setAttribute("aria-label", go.title);
    go.append(icon("i-play-sm"));
    go.addEventListener("click", () => {
      go.disabled = true;
      // Продолжение едет глубиной из меню модели, если та выбрана: ручка
      // применяет её только на подъём, будильник живой сессии её не заметит.
      // Слово way из ответа говорит, доехал ли выбор до агента: только тогда
      // ручная глубина считается потраченной.
      const effortSnapshot = chatEffortSnapshot(project, st.task || st.addr);
      continueTask(project, st.task, effortSnapshot.value)
        .then((way) => {
          if (way === "start" || way === "new" || way === "resume" ||
              way === "fresh") chatEffortSpend(project, st.task || st.addr, effortSnapshot);
        })
        .catch(console.error).finally(() => { go.disabled = false; });
    });
    row.append(go);
  }
  const send = el("button", "btn btn-acc csend", way.kind === "unassigned" ? "Начать работу" : "Отправить");
  const runKey = st.task && (way.kind === "unassigned" || st.sid)
    ? "devkit.chat.run." + chatEffortKey(project, st.task) : "";
  let runAttempt = null;
  if (runKey) {
    try { runAttempt = JSON.parse(sessionStorage.getItem(runKey) || "null"); }
    catch (err) { /* Запуск идёт даже без хранилища. */ }
    if (!runAttempt?.body?.msg_id || runAttempt.body.id !== st.task) runAttempt = null;
  }
  askPick.send = send;
  askPick.start = way.kind === "unassigned";
  askPick.runPending = Boolean(runAttempt && !st.sid);
  askPick.draft = ta.value;
  askPickRender(askPick);
  send.disabled = Boolean(way.off);
  // Вложение уезжает на сервер раньше самой реплики: агенту нужен путь, а он
  // рождается только после записи файла. Сессии у чата к этому моменту может и
  // не быть (новый разговор, чужая задача), и тогда файл ложится под свежим
  // ключом: прежде вложение без сессии пропадало молча, картинка не уезжала, и
  // человек узнавал об этом только от агента (жалоба на чат DK-460). Ключом
  // незачатого разговора стоит его запись на сервере, а не свежая: файл,
  // положенный мимо записи, не стирался бы вместе с ней.
  const shotKey = () => draft.addr !== st.addr ? draft.addr : st.sid || st.blank || "new-" + Date.now();

  // putClip кладёт одно вложение на сервер и приписывает ему путь. Вложение,
  // уже лежащее или едущее, обходит попытку: повторная кладка тех же данных
  // плодила бы файлы.
  const putClip = (clip) => {
    if (clip.path) return;
    if (clip.upload) return clip.upload;
    const owner = draft;
    owner.work = (owner.work || 0) + 1;
    clip.upload = uploadClip(clip).finally(() => {
      clip.upload = null;
      // Ссылка принадлежит тому же черновику, даже если за время загрузки
      // он сменил адрес или уже открыт другой слот.
      const current = chatDraftOwners.get(owner.key);
      if (current?.clips.includes(clip)) {
        chatDraftStore(current);
        if (current.blank) chatDraftPush(project, current.blank, current.text, current.clips.map(clipLean));
        if (chatDraftView?.draft === current) chatDraftView.draw();
      }
      chatDraftWorkDone(owner);
    });
    return clip.upload;
  };

  const uploadClip = async (clip) => {
    // Восстановленная ссылка без пути едет без данных: сама вставка умерла
    // вместе с вкладкой, и повторить её может только человек новой вставкой.
    if (clip.kind === "image" && !clip.data) {
      clip.bad = "снимок не пережил перезагрузку";
      return;
    }
    if (clip.kind !== "image" && !clip.text) {
      clip.bad = "текст не пережил перезагрузку";
      return;
    }
    clip.busy = true;
    clip.bad = "";
    try {
      let r;
      if (clip.kind === "image") {
        // Ужимается снимок здесь, а не при вставке: в коробке отправки человек
        // видит то, что вставил, а на сервер едет то, что пролезет во внешний вход.
        // На вход ужимке идёт сам клип, а не его поле: она возвращает клип
        // нетронутым для маленьких снимков, и по строке поля data с ним не
        // соберётся (живой провал DK-1483, на сервер уезжало слово undefined).
        const pic = await shrinkShot(clip);
        // dataURL это «data:<тип>;base64,<данные>»: режется он по первой запятой,
        // в самом base64 запятых нет. Тип берётся из dataURL, а не из типа
        // буфера: буфер иногда называет вид иначе, чем то, что реально пришло.
        const raw = String(pic.data);
        const cut = raw.indexOf(",");
        const kind = (raw.match(/^data:([^;,]+)/) || [])[1] || pic.kind;
        r = await api(chatsURL(project) + "/" + encodeURIComponent(shotKey()) + "/shot", {
          method: "POST",
          body: { kind, data: cut >= 0 ? raw.slice(cut + 1) : raw },
        });
      } else {
        r = await api(chatsURL(project) + "/" + encodeURIComponent(shotKey()) + "/clip", {
          method: "POST",
          body: { text: clip.text },
        });
      }
      if (!r.ok) {
        clip.bad = r.body.error || "вложение не легло";
        return;
      }
      if (!r.body.path) {
        clip.bad = "сервер не назвал путь вложения";
        return;
      }
      clip.path = r.body.path;
      clip.bytes = r.body.bytes || clip.bytes || 0;
    } catch (err) {
      clip.bad = String(err && err.message || err);
    } finally {
      clip.busy = false;
    }
  };

  // addClip добавляет вложение в список текущей реплики. Точная копия уже
  // лежащего не добавляется второй раз: существующий блок мигает, и человек
  // видит, что вставка уже при деле.
  const addClip = (clip) => {
    if (draft.discarded) return;
    const body = clip.data || clip.text || "";
    const was = draft.clips.find((c) => c.kind === clip.kind && (c.data || c.text) === body);
    const shown = was || clip;
    shown.hi = true;
    if (was) drawClips();
    else {
      putClip(clip);
      keepClips(draft.clips.concat([clip]));
    }
    setTimeout(() => {
      shown.hi = false;
      if (chatDraftView?.draft.clips.includes(shown)) chatDraftView.draw();
    }, 1200);
  };

  const readySend = () => { send.disabled = Boolean(way.off || draft.addr !== st.addr); };
  const saveRunAttempt = (attempt) => {
    runAttempt = attempt;
    askPick.runPending = Boolean(attempt && !st.sid);
    try {
      if (attempt) sessionStorage.setItem(runKey, JSON.stringify(attempt));
      else sessionStorage.removeItem(runKey);
    } catch (err) { /* Попытка остаётся у открытой панели. */ }
    askPickRender(askPick);
  };
  const submitRun = async (attempt, m, readFirst) => {
    const r = await chatRunWithReceipt(project, attempt.body, readFirst, !st.sid);
    if (st.sid && r.status === 404 && r.body.missing) return;
    if (r.body.expired || r.body.unknown || (r.ok && !r.body.session)) {
      if (r.body.expired) saveRunAttempt(null);
      const why = apiSaid(r) || "запуск не назвал разговор";
      if (m) echo.held(m, why, st.task, true);
      else sayResult(why, true);
      return;
    }
    saveRunAttempt(null);
    if (!r.ok) throw new Error(apiSaid(r));
    if (m && (!st.sid || st.sid === r.body.session || st.entry?.tmux === r.body.session)) {
      m.wire = r.body.wire || attempt.body.text;
      echo.sent(m);
    }
    chatEffortSpend(project, st.task, attempt.effort);
    askPick.start = false;
    askPickRender(askPick);
    if (st.sid) {
      echo.reconcile(shownFeed);
      return;
    }
    if (r.body.way === "appserver") {
      chatMove(project, st.sid || st.addr, r.body.session);
      switchChat(r.body.session);
    } else {
      if (m) echo.mark(m, r.body.session);
      chatWait(project, r.body.session, st.addr).catch(console.error);
    }
  };
  const takeDraft = () => {
    const sent = { clips: draft.clips, height: draft.height,
      revision: draft.revision, heightRevision: draft.heightRevision };
    ta.value = draft.text = "";
    draft.clips = [];
    draft.height = 0;
    grow.minimum(0);
    chatDraftStore(draft);
    if (draft.blank) flushDraft();
    drawClips();
    return sent;
  };

  const post = (text, sel, withClips, took, scenario, proposal, selection, retry) => {
    const effortAddr = st.task || draft.addr;
    const effortSnapshot = retry ? retry.effortSnapshot : chatEffortSnapshot(project, effortAddr);
    const launch = retry?.launch || (way.kind === "new" ? {
      ...(st.entry && st.entry.model ? { model: st.entry.model, harness: st.entry.pickHarness || "" } : chatModelPref(st.models)),
      effort: effortSnapshot.value, effortSnapshot, chat: st.blank || "", id: st.task || ""
    } : null);
    // Пузырь встаёт в ленту до похода на сервер, как в мессенджерах: ждать
    // ответа ручки, а потом ещё и записи в транскрипт, значит показывать
    // человеку пустоту в ответ на нажатие.
    // Агенту едет реплика с префиксом выделения, а в ленте пузырь показывает
    // слова человека и пометку: простыня выделения в ленте закрыла бы разговор.
    const spots = took && took.length ? pickPrefix(took) : "";
    const wire0 = spots + (sel ? selPrefix(sel) + text : text);
    const m = echo.add(text, (again) => post(text, sel, withClips, took, scenario, proposal, selection, again),
      retry?.wire || wire0, sel, withClips, retry?.id, scenario, proposal, selection, launch, effortSnapshot);
    send.disabled = true;
    // Первая реплика поднимает сессию, а повтор после смерти уточняет исход
    // по квитанции. Доказанный отказ допускает новый запуск. Неизвестный
    // исход удерживает пузырь с причиной, второй процесс не поднимается.
    const lift = (wire, tries) => {
      chatRaise(project, { ...st, blank: launch.chat, task: launch.id }, wire, launch,
        (name) => echo.mark(m, name))
        .then((got) => {
          if (got && got.held) { echo.held(m, got.held, undefined, true); busy.off(); return; }
          if (got === false || (got && got.failed)) {
            echo.bad(m, got && got.failed || "чат не поднялся");
            busy.off();
            return;
          }
          // Долгий подъём не хоронит реплику: пузырь остаётся с причиной и
          // ждёт эха, а фоновый опрос chatWait пришьёт ленту сам. Плашку
          // гасит сама причина, хуком onHeld.
          if (got === "dead") {
            // Клиент завершился до появления ленты. Повтор проверит квитанцию запуска.
            const dead = chatDeadOf(project, st.addr);
            if (tries < CHAT_LIFT_TRIES) {
              lift(wire, tries + 1);
              return;
            }
            echo.held(m, (dead && dead.why) || CHAT_LIFT_DEAD_WHY);
            busy.off();
          } else if (got === "waiting") echo.held(m, CHAT_WAIT_WHY);
          else {
            echo.sent(m);
            if (got?.session) {
              chatMove(project, st.addr, got.session);
              switchChat(got.session);
            }
          }
        })
        .catch((err) => { echo.bad(m); busy.off(); console.error(err); })
        .finally(readySend);
    };
    // Дорога реплики выбрана заранее, а путь вложения приклеивается к ней
    // первой строкой: у всех дорог он один и тот же.
    const go = (wire) => {
      echo.wire(m, wire);
      if (selection || scenario || proposal) {
        const confirmation = proposalConfirmation(m);
        api(chatsURL(project) + "/" + encodeURIComponent(st.sid) + "/say", {
          method: "POST", body: { text: selection ? wire : text, msg_id: m.id, ...(selection ? { selection } : scenario ? { scenario } : { proposal }) },
        }).then((r) => {
          if (!r.ok) {
            if (r.body.refused) {
              echo.refused(m, r.body.refused, confirmation);
              sayResult(r.body.refused, true);
              return;
            }
            if (r.status >= 500) echo.bad(m, r.body.error || "реплика не ушла");
            else echo.held(m, r.body.error || "ответ не принят");
            sayResult(r.body.error || "ответ не принят", true);
          } else if (confirmation && r.body.way === "dup" && !r.body.was) {
            echo.bad(m, ECHO_LOST_WHY);
          } else {
            if (r.body.wire) m.wire = r.body.wire;
            echo.sent(m);
            if (selection) {
              askPickConfirm(askPick, selection);
              askPickWire(feed, ta, askPick);
            }
            if (confirmation) sayResult("Ответ по разбору доставлен", false);
            else if (r.body.message) sayResult(r.body.message, false);
          }
        }).catch((err) => {
          echo.bad(m, confirmation ? ECHO_LOST_WHY : undefined);
          console.error(err);
        }).finally(readySend);
        return;
      }
      if (way.kind === "task") {
        // Реплика ждущей задаче: ручка кладёт её безадресной строкой во вход.
        // Ленты у такой строки нет, и пузырь тут единственный след ответа,
        // поэтому панель после удачи не перерисовывается: перерисовка стирала
        // пузырь сразу же, и нажатие выглядело так, будто ничего не случилось.
        answerTask(project, st.task, wire)
          .then((got) => {
            if (!got) {
              echo.bad(m);
              return;
            }
            // Ведущей сессии у задачи нет: строка лежит во входе задачи и
            // ждёт её. Это доставка в очередь, и пузырь называет очередь
            // одной строкой: сессия задачи заберёт строку первым же ходом, а
            // ждущую строку доски будит сторожок тиком. Прежде тут стояло
            // «доставлено», пузырь снимался через десять секунд, и реплика
            // уходила безадресной в чужой ход (живой случай DK-466).
            if (got.undelivered) echo.queued(m, got.why || taskQueueWhy(st.task), st.task);
            else echo.sent(m);
          })
          .catch((err) => { echo.bad(m); console.error(err); })
          .finally(readySend);
        return;
      }
      if (launch) {
        lift(wire, 1);
        return;
      }
      busy.on(st.sid);
      // Все попытки отправки одной реплики используют один ключ, по которому
      // сервер распознаёт повтор. Глубина из меню едет рядом. Codex применяет
      // её в следующем ходе, в том числе после восстановления. Терминальный
      // клиент получает её при подъёме процесса.
      m.flying = true;
      const armEffort = effortSnapshot.value;
      const sayBody = { text: wire, msg_id: m.id };
      if (armEffort) sayBody.effort = armEffort;
      api(chatsURL(project) + "/" + encodeURIComponent(st.sid) + "/say",
        { method: "POST", body: sayBody })
        .then((r) => {
          if (!r.ok) {
            // Отказ ручки (сокет не отозвался, разговора нет): пузырь остаётся с
            // пометкой и кнопкой повтора, а не пропадает молча, унося с собой
            // набранное. Удача молчит: реплика и так видна в ленте.
            busy.off();
            if (r.body.refused) {
              echo.refused(m, r.body.refused);
              sayResult(r.body.refused, true);
              return;
            }
            echo.bad(m, r.body.error || "реплика не ушла");
            // Отказ с именем клина (клиент не подтвердил доставку) перечитывает
            // панель сразу: сервер уже запомнил молчащий канал, и плашка клина
            // с кнопкой выхода обязана встать здесь, а не при следующем заходе.
            if (r.body.stuck) repaintChat().catch(console.error);
            // Про первый неудачный заход человеку сообщать нечего: реплику
            // дожимает очередь сама, а пузырь уже помечен и держит кнопку
            // повтора. Счёт отказов тут общий с экраном: связь одна на всё, и
            // порог у неё один (LOST_TRIES). Слова приходят, только когда она
            // не вернулась за несколько заходов подряд (замечание пользователя
            // про уведомление о штатной ситуации).
            lostTries += 1;
            if (lostTries >= LOST_TRIES) {
              sayResult(r.body.error || "реплика не ушла", true);
            }
            return;
          }
          // Реплика ушла, значит связь есть: счёт отказов обнуляется тем же
          // местом, что и у экрана.
          lostGone();
          const delivery = r.body.way === "dup" ? r.body.was : r.body.way;
          if (r.body.way === "dup" && !delivery) {
            echo.bad(m, r.body.message);
            return;
          }
          // Слова дороги (DK-480): ответ отпустил запертый вопрос, строка с !
          // уехала текстом мимо терминала. Удача обычной доставки молчит.
          if (r.body.note) sayResult(r.body.note);
          if (r.body.app_message_id) m.appMessageID = r.body.app_message_id;
          // Дорога вопроса (way=ask) отвечает итогом сама: принятый ответ,
          // откладывание в файл задачи и отказ мёртвого окна (DK-1399)
          // называются словами, отказ идёт ошибкой. Пузырь вслед словам держит
          // причину: «отправлено» на непринятом ответе читалось бы удачей
          // доставки, а отложенная реплика стоит очередью файла задачи, как у
          // дороги задачи выше.
          // «queued» означает, что сервер сохранил реплику до следующего
          // хода Codex или до ответа на запертый вопрос (DK-1300). Пузырь
          // показывает причину ожидания. «held» с полем stuck означает
          // отказ доставки. В других ответах stuck называет очередь клиента,
          // например ожидание сброса квоты.
          if (r.body.way === "ask") {
            if (r.body.wire) m.wire = r.body.wire;
            if (r.body.message) sayResult(r.body.message, Boolean(r.body.refused));
            if (r.body.refused) echo.held(m, r.body.refused);
            else if (r.body.held) echo.queued(m, r.body.why || "реплика отложена в файл задачи", r.body.task);
            else echo.sent(m);
          } else if (r.body.stuck && r.body.way === "held") echo.held(m, r.body.stuck);
          else if (r.body.stuck) echo.queued(m, r.body.stuck);
          else if (r.body.way === "queued") echo.queued(m, r.body.message);
          else echo.sent(m);
          if (m.appMessageID) echo.reconcile(shownFeed);
          // Реплика подняла сессию сама (чата без сессии не бывает после первой
          // же реплики): дальше разговор идёт в ней, и панель переезжает туда.
          // Успех расходует глубину, отправленную этим запросом.
          if (delivery === "start" || delivery === "resume" || delivery === "fresh" || delivery === "appserver") {
            chatEffortSpend(project, st.task || draft.addr, effortSnapshot);
          }
          if (r.body.way === "start") {
            // Адрес едет с вызовом: chatMove перевезёт персист отправки к
            // родившемуся разговору, и пузырь встанет в ленту нового sid
            // раньше транскрипта, а не исчезнет вместе с переездом.
            chatWait(project, r.body.tmux, st.sid).catch(console.error);
            return;
          }
          // Резюм поднимает новую tmux-сессию, и состояние диалога меняется:
          // список надо перечитать, иначе следующая реплика опять пошла бы
          // резюмом и завела второго агента.
          if (r.body.way === "resume") repaintChat().catch(console.error);
        })
        .catch((err) => {
          busy.off();
          echo.bad(m, String(err.message || err));
          console.error(err);
        })
        .finally(() => {
          m.flying = false;
          readySend();
        });
    };
    // Не легло вложение, значит реплика не уходит вовсе: агент ответил бы на
    // половину сказанного, а человек считал бы, что картинку или фрагмент тот
    // видит. Причина сказана словами, пузырь остаётся с пометкой и повтором.
    // Провод восстановленной записи уже несёт свои префиксы, и догружать
    // ничего не надо: ключ тот же, и кладка была бы второй.
    if (retry?.wireReady) {
      go(retry.wire);
      return;
    }
    Promise.all((withClips || []).map((c) => putClip(c)))
      .then(() => {
        const bad = (withClips || []).find((c) => !c.path);
        if (bad) {
          echo.bad(m);
          sayResult("вложение не ушло: " + (bad.bad || "без причины"), true);
          drawClips();
          readySend();
          return;
        }
        go(attachPrefix(withClips) + wire0);
      })
      .catch((err) => {
        echo.bad(m);
        sayResult("вложение не ушло: " + err, true);
        drawClips();
        readySend();
        console.error(err);
      });
  };

  const fire = () => {
    if (send.disabled || draft.addr !== st.addr) return;
    if (runAttempt && way.kind === "unassigned") {
      send.disabled = true;
      const m = echo?.message(runAttempt.body.msg_id);
      const { height } = runAttempt;
      const { revision, heightRevision } = draft;
      submitRun(runAttempt, m, true).catch(err => {
        if (m && !draft.text && !draft.clips.length && draft.revision === revision) {
          ta.value = draft.text = m.text;
          draft.clips = m.clips;
        }
        if (!draft.height && draft.heightRevision === heightRevision) {
          draft.height = height || 0;
          grow.minimum(draft.height);
        }
        chatDraftStore(draft);
        drawClips();
        grow.resize();
        if (m) echo.held(m, String(err.message || err));
        else sayResult(String(err.message || err), true);
      }).finally(readySend);
      return;
    }
    const scenario = null;
    const selection = askPick.selection || null;
    let proposal = null;
    if (askPick.proposalDraft) {
      try { proposal = !ta.value.trim() && askPick.proposalDraft.decisions.length ? proposalAnswer(askPick.proposalDraft) : proposalComment(askPick.proposalDraft); }
      catch (err) { sayResult(err.message, true); return; }
    }
    const text = ta.value;
    if (way.kind === "unassigned") {
      send.disabled = true;
      const pick = st.entry && st.entry.model
        ? { model: st.entry.model, harness: st.entry.pickHarness || "" } : chatModelPref(startModels);
      const option = startModels.find((m) => m.model === pick.model && m.harness === pick.harness);
      const effortSnapshot = chatEffortSnapshot(project, st.task);
      // Отправленное отделяется до запроса. Поле уже держит следующий черновик.
      const sent = takeDraft();
      const sentClips = sent.clips;
      const owner = draft;
      owner.work = (owner.work || 0) + 1;
      const claim = msgKey();
      const launch = async () => {
        const m = text.trim() || sentClips.length ? echo.add(text, null, text, null, sentClips, claim) : null;
        try {
          await Promise.all(sentClips.map(putClip));
          const bad = sentClips.find((c) => !c.path);
          if (bad) throw new Error(bad.bad || "вложение не ушло");
          const wire = attachPrefix(sentClips) + text;
          if (m) echo.wire(m, wire);
          const attempt = { height: sent.height, effort: effortSnapshot, body: {
            id: st.task, intent: "chat", text: wire, harness: option?.harness || "",
            tier: option?.tier || "", effort: effortSnapshot.value, msg_id: claim,
          } };
          saveRunAttempt(attempt);
          await submitRun(attempt, m, false);
        } catch (err) {
          if (draft.revision === sent.revision) {
            ta.value = draft.text = text;
            draft.clips = sentClips;
          }
          if (draft.heightRevision === sent.heightRevision) {
            draft.height = sent.height;
            grow.minimum(draft.height);
          }
          chatDraftStore(draft);
          drawClips();
          grow.resize();
          if (m) echo.held(m, String(err.message || err));
          else sayResult(String(err.message || err), true);
        } finally {
          readySend();
          chatDraftWorkDone(owner);
        }
      };
      launch().catch(console.error);
      return;
    }
    if (!text.trim() && !(draft.clips.length && !goalOut) && !selection && !(proposal && proposal.mode !== "comment")) return;
    // Реплика циклу цели уходит очередью «Входящих», пузырь ей рисует сама
    // очередь. Эхо транскрипта ей не положено: в ленту витка она попадёт
    // только подхватом, а не записью клиента.
    if (goalOut) {
      ta.value = "";
      keepText();
      goalOut.send(text).catch(console.error);
      return;
    }
    if (selection) {
      askPickRemember(askPick, selection);
      if (!text.trim() && askPick.recommended) selectionSaidWrite(selection, "По рекомендации");
    }
    askPick.put = "";
    askPick.draft = "";
    if (proposal && proposal.mode === "comment") askPick.proposalDraft.decisions = [];
    else askPick.proposalDraft = null;
    askPick.selected = null;
    askPick.ordinary = null;
    askPick.touched = false;
    askPickSave(st.addr, askPick);
    askPickRender(askPick);
    // Вложения и высота относятся к отправленной реплике. Выделение и
    // выбранные места едут тем же запросом.
    const sent = takeDraft();
    post(text, pinnedSel || grabSelection(), sent.clips, picks, scenario, proposal, selection);
    pinnedSel = null;
    picks = [];
    // Выбор кончился вместе с репликой: места уехали, и держать экран в режиме
    // выбора незачем.
    pickSet(false);
    drawClips();
  };
  // Enter отправляет, перенос строки идёт через Shift+Enter: разговор набирают
  // короткими репликами, и тянуться к кнопке на каждой из них незачем.
  // Вставка из буфера: скриншот и длинный текст ложатся блоками в строку
  // отправки, а агенту уезжают ссылками на файлы, которые он прочитает своим
  // Read (замечание 4). Бинарной передачи через канал сессий тут нет и не
  // нужно. Короткий текст остаётся в поле: реплику набирают словами, а не
  // файлом.
  ta.addEventListener("paste", (ev) => {
    const items = (ev.clipboardData && ev.clipboardData.items) || [];
    for (const it of items) {
      if (!it.type || it.type.indexOf("image/") !== 0) continue;
      const file = it.getAsFile && it.getAsFile();
      if (!file) continue;
      if (ev.preventDefault) ev.preventDefault();
      const reader = new FileReader();
      const owner = draft;
      owner.work = (owner.work || 0) + 1;
      reader.onloadend = () => chatDraftWorkDone(owner);
      reader.onload = () => {
        addClip({ kind: "image", data: String(reader.result || ""), name: "снимок" });
      };
      reader.readAsDataURL(file);
      return;
    }
    const text = ev.clipboardData ? ev.clipboardData.getData("text/plain") : "";
    if (text && runesOf(text) >= CHAT_FOLD_RUNES) {
      if (ev.preventDefault) ev.preventDefault();
      addClip({ kind: "frag", text, name: "фрагмент" });
    }
  });
  // Enter на телефоне это перевод строки, а не отправка: виртуальная
  // клавиатура шлёт его тем же ключом, и недописанная реплика уезжала с
  // полуслова (жалоба пользователя). Устройство различается указателем:
  // грубый указатель это палец. На столе всё как было, а Cmd или Ctrl с
  // Enter шлют всегда, привычной парой.
  ta.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter" || ev.isComposing) return;
    if (ev.metaKey || ev.ctrlKey) {
      ev.preventDefault();
      fire();
      return;
    }
    if (ev.shiftKey || touchPointer()) return;
    ev.preventDefault();
    fire();
  });
  send.addEventListener("click", fire);
  // Список чатов app-server называет протокол, а начало и конец хода
  // открытой панели сообщает /status. У терминальных чатов право на стоп
  // по-прежнему определяется записью реестра и своим окном tmux.
  const stop = appChat || chatStoppable(st) ? chatStopBtn(project, st, busy) : null;
  if (stop) {
    stop.hidden = appChat;
    row.append(stop);
  }
  busy.onState = (b) => {
    bye.seen(b);
    if (appChat) stop.hidden = !b.canInterrupt;
  };
  row.append(send);
  // Порядок узлов и есть положение хвата: полоса стоит первой в коробке, то
  // есть над полем.
  box.append(grip, ta, row);
  composer.append(box);
  if (appChat) wrap.append(composer);

  // Живое панели поднимается тут, одной функцией на два случая: первую сборку
  // и возврат в этот же разговор из пула. Уход с разговора гасит его потоки
  // (closeChatLive), и прежде поднять их обратно можно было только пересборкой
  // всей панели: она стоила второй перерисовки, а лента, собранная заново,
  // мигала пустотой между показом и приездом дельты (жалоба пользователя).
  // Разметка при возврате остаётся прежней, поднимаются только потоки, а
  // дельта ленты дописывается по ключам в тот же список.
  //
  // again это возврат: одноразовое (лечение клина, пришивание нового чата,
  // слова пустой ленты) при нём не повторяется, оно уже сделано и стоит на
  // экране.
  const arm = (again) => {
    draft = chatDraftOwner(st);
    draft.parked = false;
    const view = { draft, draw: drawClips, moving: readySend };
    chatDraftView = view;
    if (again) {
      ta.value = draft.text;
      grow.minimum(draft.height);
      drawClips();
    }
    chatLive.push(() => {
      if (draftTimer) flushDraft();
      if (chatDraftView === view) chatDraftView = null;
    });
    // Переход по цитате ищет исходную реплику в ленте этого разговора: панель
    // на экране одна, и ссылка на её ленту живёт тут.
    chatFeedBox = feed;
    chatLive.push(() => {
      if (chatFeedBox === feed) chatFeedBox = null;
    });
    if (armArchive) armArchive();
    // Дожим неушедшего зовёт ту же отправку, что и кнопка. Очередь поднимается
    // заново: остановленная закрытием, она больше не дожимает и не принимает
    // реплик, и вернувшийся в разговор человек писал бы в мёртвую очередь.
    // Ключ очереди это разговор, а не дверь: реплика уезжает ручкой /say
    // своего sid, и очередь обязана жить тем же ключом, иначе дверь, открывающая
    // каждый раз другой разговор (чат доски, чат задачи), показывала чужие
    // пузыри над очередным разговором (DK-1379). Дверной адрес остаётся у
    // разговора, который ещё не родился: сессию поднимет сама первая реплика,
    // и пришивание перенесёт запись в ключ родившегося sid.
    // Открывшаяся с родившимся разговором дверь заодно разбирает свой старый
    // ключ: узнанные записи переезжают в ключ своего разговора, неузнанные
    // показываются один раз и снимаются.
    const legacy = st.sid && st.addr && st.addr !== st.sid
      ? echoSweep(project, st.addr, st.chats) : [];
    echo = makeEcho(project, pend, feed, st.sid || st.addr,
      (rec) => post(rec.text, null, rec.clips, null, rec.scenario, rec.proposal, rec.selection, rec), legacy);
    chatLive.push(echo.stop);
    if (st.sid && runAttempt) {
      submitRun(runAttempt, echo.message(runAttempt.body.msg_id), true)
        .catch(err => sayResult(String(err.message || err), true));
    }
    if (st.sid && st.task && st.entry?.protocol) {
      const restored = echo;
      const sayURL = chatsURL(project) + "/" + encodeURIComponent(st.sid) + "/say";
      restored.restoreReceipts(id => api(sayURL, { method: "POST", body: { msg_id: id, receipt_only: true } }),
        (m, receipt) => {
          if (receipt.was === "appserver") chatEffortSpend(project, st.task, m.effortSnapshot);
          restored.reconcile(shownFeed);
        });
    }
    grow.arm();
    // Причина на пузыре гасит плашку работы: агент не работает, и мигать о
    // работе поверх причины значило бы врать. Гашение явное (halt): занятость,
    // которую сервер ещё видит по хвосту транскрипта, плашку обратно не
    // поднимет, пока опрос не застанет сессию свободной.
    echo.onHeld = () => busy.halt();
    chatLive.push(busy.shut);
    // Плашка относится к подъёму сессии старого адреса. При первой
    // отправке из нового чата ожидание видно на самой реплике.
    if (!st.dead && !chatIsNew(st.addr) && !st.blank && !st.sid && st.lift) busy.raise();
    // Слежение за состоянием чата (DK-893). Плашка встаёт по ответу сервера, а
    // не по нажатию «Отправить»: открытие чата, перезагрузка страницы и заход с
    // другого устройства посреди чужого хода показывают её сразу. Слежение
    // поднимается и при возврате в разговор: уход с панели его снял.
    if (st.sid) busy.watch(st.sid);
    // И само ожидание тоже возобновляется: опрос реестра прежней вкладки умер
    // вместе с ней, а реплика в персисте помнит имя tmux своего подъёма. Как
    // только сессия назовётся, панель переедет на живой sid и покажет
    // транскрипт (пришивание, вторая половина chatSewn).
    // Ждёт сессию не только адрес new: чат записи накопителя открывают её же
    // ID, разбор поднимают отдельной кнопкой, и панель для такого адреса
    // собирается один раз (живой случай: человек открыл пустой чат записи,
    // поднял разбор, кружок ожил, а лента осталась пустой до перезагрузки).
    if (!again && (chatIsNew(st.addr) || st.blank || (!st.sid && st.task))) {
      const names = echo.raised();
      // Имя подъёма берётся у реплики, а нет её, так у запуска работы: у
      // конвейера задачи и у разбора записи это память подъёма, а у идущей
      // работы её живая tmux-сессия. Ждут они одного и того же, сессии,
      // которая вот-вот назовётся.
      const name = names.length ? names[names.length - 1] : st.lift;
      if (name && !st.dead) chatSewLoop(project, name, st.addr, 2000, 150).catch(console.error);
    }
    // Клин лечится сам и молча. Плашки над полем ввода тут больше нет: разговор
    // должен просто работать, а постфактум в ленте остаётся одна спокойная
    // строка, которую пишет сервер (решение пользователя).
    if (!again && st.entry && st.entry.heal) healWedge(project, st, busy).catch(console.error);
    // Выделение подхватывается, пока человек его держит.
    document.addEventListener("selectionchange", catchSel);
    chatLive.push(() => document.removeEventListener("selectionchange", catchSel));
    watchClientAsk(project, st, askBox, feed, ta, askPick);
    if (st.error) {
      if (!again) say(feed, "error", st.error, [pend]);
    } else if (st.lost) {
      // Ленту потерянного адреса не открыть, и честнее сказать это словами, чем
      // показать пустоту или ошибку загрузки.
      if (!again) say(feed, "empty", "разговора с этим адресом в проекте нет", [pend]);
    } else if (!st.sid) {
      if (!again) {
        // Слова пустой ленты пишутся до пузырей и после них снимаются: реплика,
        // пережившая перезагрузку, уже стоит в панели, и просить написать её
        // ещё раз экран не вправе.
        say(feed, "empty", st.dead
          ? st.dead.why + (st.dead.tail ? "\n\nПоследние строки терминала:\n" + st.dead.tail : "")
          : st.lift
          ? "работа поднята, сессия " + st.lift + " вот-вот назовётся в реестре: " +
            "разговор откроется сам, ждать нажатий не надо"
          : st.unassigned
          // У записи без назначения прежние беседы остаются в списке шапки.
          ? ""
          : st.fresh
          ? "новый чат: напишите первую реплику, она и поднимет сессию"
          // Про пустоту говорит либо заголовок панели, либо лента, но не оба
          // разом: у задачи имя стоит в заголовке, и ленте остаётся одно
          // короткое предложение про то, с чего начать.
          : st.task
          ? (armArchive ? "" : "разговоров по задаче ещё не было, напишите первую реплику")
          : (st.note || "чатов тут пока нет, заведите новый кнопкой «+»"), [pend]);
        echo.redraw();
      }
    } else {
      // keep это возврат: лента поднимается на том же узле, старые записи
      // остаются на местах, а приехавшая дельта дописывается по ключам.
      wireChatFeed(project, feed, st.sid, (item) => {
        busy.saw(item);
        loginSaw(bye, item);
      }, (list) => {
        shownFeed = list;
        echo.reconcile(list);
        loginSawAll(bye, list);
        askPickWire(feed, ta, askPick);
      }, again, pend).catch(console.error);
    }
  };
  arm(false);
  // Панель отдаёт свой подъём наружу: слот пула запомнит его и позовёт, когда
  // человек вернётся в этот разговор.
  chatArm = arm;
  return wrap;
}

// Как часто панель переспрашивает клиента о вопросе, на котором он стоит.
// Вопрос приходит не мгновенно: клиент рисует его через секунду-другую после
// подъёма, и без опроса человек снова остался бы перед пустой лентой.
const ASK_POLL = pollRate("ask", 3000);

// Через сколько панель перечитывает снимок после своего же хода. Клиент рисует
// новый экран не мгновенно, а ждать целый шаг опроса (ASK_POLL) значит держать
// человека перед прежним видом блока.
const ASK_MOVE = 400;

// Опрос вопроса клиента: пока панель открыта и вопрос не отвечен, она
// переспрашивает сервер. Снимок панели tmux стоит подпроцесса, поэтому ходит
// опрос только у разговора с живой tmux-сессией дашборда: у чужого окна
// спрашивать нечего и нечем.
function watchClientAsk(project, st, box, feed, ta, pick) {
  const sid = st.sid;
  // Живой tmux тут больше не условие. Вопрос агента лежит признаком ожидания, и
  // разговору с чужим окном он приходит наравне с нашим: спрашивал заход, а не
  // клиент. Дорогой разбор панели остался на сервере и заводится только там,
  // где tmux-сессия и правда есть (DK-652).
  if (!sid) return;
  pick.askReady = false;
  let stop = false;
  let next = null;
  chatLive.push(() => {
    stop = true;
    if (next) next();
    next = null;
  });
  const tick = async () => {
    if (stop) return;
    // Отвергнутый fetch (обрыв связи, сон ноутбука) не должен гасить опрос
    // навсегда: без try/catch первое же исключение обрывало бы цепочку
    // setTimeout, и галочки при вариантах стояли бы до перезагрузки страницы
    // (живой случай DK-964). Индикатор занятости рядом переживает то же самое.
    try {
      const r = await api(chatsURL(st.project || project) + "/" + encodeURIComponent(sid) + "/ask");
      if (stop || !r.ok) return;
      pick.askReady = true;
      let ask = r.body.ask || null;
      if (pick.proposalDraft && (ta.value || pick.touched)) ask = pick.ask;
      else if (askPickKey(pick.ask) !== askPickKey(ask)) {
        pick.selected = null;
        pick.ordinary = null;
        pick.answer = null;
        pick.selection = null;
        pick.choices = {};
        pick.attached = {};
        pick.touched = false;
        askPickRender(pick);
        pick.proposalDraft = null;
      }
      const continuation = r.body.continuation || "";
      pick.continuation = continuation;
      // Запертость журнала приходит тем же ответом и без разобранного вопроса:
      // плашка состояния стоит в том же боксе, что и блок (DK-1300, случай 03).
      const stuck = r.body.stuck || "";
      // Признак ожидания и есть тот повод, по которому панель вешает галочки
      // на строки вариантов в ленте: заход спросил человека и стоит, пока
      // ответа нет (DK-864, форма DK-1374). Слова реплики для этого не
      // разбираются: набор галочек держит признак.
      pick.ask = ask && ask.kind === "agent" ? ask : null;
      pick.on = Boolean(pick.ask && !(pick.history || []).some((record) => record.confirmed && askPickKey(record.ask) === askPickKey(pick.ask)));
      if (!pick.on && pick.put) askPickPut(ta, pick, "");
      paintClientAsk(project, st, box, ask, tick, ta, pick, stuck);
      askPickWire(feed, ta, pick);
      // Опрос идёт и при открытом вопросе: галочки вешаются не только от наших
      // нажатий (человек вправе ответить и руками в tmux), а перерисовка стоит
      // на подписи снимка, поэтому лишних сборок это не даёт.
    } catch (err) {
      // Молчим: следующий шаг всё равно планируется ниже, а строка в консоли
      // на каждый обрыв связи только шумела бы.
    } finally {
      if (!stop) next = pollOnce(ASK_POLL, () => { next = null; tick().catch(console.error); });
    }
  };
  tick().catch(console.error);
}

// Блок вопроса: сам вопрос словами и кнопка на каждый вариант. Ответ уезжает
// клиенту клавишами, а дашборд ничего за человека не подтверждает и в конфиг
// подписки не пишет: решение остаётся его, меняется только место, где он его
// принимает.
// Блок вопроса клиента: варианты списком. Ответ уезжает клиенту клавишами, а
// дашборд ничего за человека не подтверждает и в конфиг подписки не пишет:
// решение остаётся его, меняется только место, где он его принимает.
//
// Перерисовывается тут один этот блок, а не лента.
// Строка варианта: слова, а пояснение клиента второй строкой мельче.
function askOptLine(opt, pick) {
  const line = el("button", "caskopt");
  line.type = "button";
  const words = el("span", "caskwords");
  words.append(el("span", "casklabel", opt.text));
  if (opt.desc) words.append(el("span", "caskwhy", opt.desc));
  line.append(words);
  line.addEventListener("click", (ev) => {
    ev.stopPropagation();
    pick();
  });
  return line;
}

// Блок вопроса помощника пароля askpass (DK-772): sudo или ssh без терминала
// зовут дашборд вместо своего диалога, и закрытое поле тут же в панели
// заменяет терминальный ввод. Отвечается вопрос своей дорогой,
// POST .../askpass, а не общей ask: там текст ответа разбирается как вариант
// или свободный ответ клиента, и пароль с ними мешать нельзя. Значение поля
// никуда, кроме тела этого запроса, не уходит: ни в ленту, ни в
// localStorage.
function paintAskpassAsk(project, st, box, ask) {
  const head = el("div", "caskh");
  head.append(el("b", "", "Пароль просит sudo"));
  const left = waitLeft(ask.until, Date.now());
  if (left) head.append(el("span", "n", left === "срок вышел" ? left : "осталось " + left));
  box.replaceChildren(head);
  box.append(el("div", "caskhint", ask.text || "sudo просит пароль"));

  const row = el("div", "caskfree");
  const field = el("input", "dwhyin");
  field.type = "password";
  field.autocomplete = "off";
  field.placeholder = "Пароль";
  const send = el("button", "btn btn-sm btn-acc", "Отправить");
  const cancel = el("button", "btn btn-sm", "Отменить");
  let busy = false;
  const post = async (body) => {
    if (busy) return;
    busy = true;
    box.classList.add("busy");
    try {
      const r = await api(chatsURL(st.project || project) + "/" +
        encodeURIComponent(st.sid) + "/askpass", { method: "POST", body });
      if (!r.ok) sayResult(r.body.error || "ответ не ушёл", true);
      field.value = "";
    } finally {
      busy = false;
      box.classList.remove("busy");
    }
  };
  send.addEventListener("click", (ev) => {
    ev.stopPropagation();
    const typed = field.value;
    if (!typed) {
      sayResult("пароль пуст: печатать нечего", true);
      return;
    }
    post({ id: ask.id, text: typed });
  });
  cancel.addEventListener("click", (ev) => {
    ev.stopPropagation();
    post({ id: ask.id, cancel: true });
  });
  field.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      send.click();
    }
  });
  row.append(field, send, cancel);
  box.append(row);
}

// Вопросы признака: пачка едет полем `steps`, одиночный вопрос ручка дублирует
// в `text` и `options` (agentAskOf в waiting.go). Галочки вешаются на всю пачку:
// промах DK-891 случился как раз на четырёх развилках, и человек, которому
// показали одну, ответил бы на одну.
function askCardSteps(ask) {
  const steps = (ask.steps || []).filter((step) => step && (step.text || (step.options || []).length));
  if (steps.length) return steps;
  return [{ snapshot: ask.snapshot, fork: ask.fork, text: ask.text, options: ask.options, multi: ask.multi, scenario: ask.scenario, proposal: ask.proposal, prepared: ask.prepared }];
}

// Галочки при строках вариантов в ленте (DK-864, форма DK-1374). Вопрос идёт
// текстом реплики разговора, а панель по признаку ожидания вешает интерактивные
// галочки на строки вариантов и чуть подсвечивает их. Признак, а не разбор
// реплики, держит и набор галочек, и живучесть: пока он жив, отметки стоят,
// реплика «кэш» от продления кеша и своя реплика человека их не снимают. При
// промахе копирования блока агентом панель дописывает те же строки вопроса
// текстом той же формы в конец ленты, и галочки висят на них. Плашек про
// отсутствующий блок и карточек с шапкой вовсе нет.
//
// Отметка собирает строку ответа «имя развилки и номер» в поле ввода, снятая
// её оттуда убирает, отправляет обычная кнопка чата. У свободного вопроса
// `taskctl ask --question` имени развилки нет, и варианты там идут строками
// без галочек: отвечают на него своими словами.

// askPickLabel достаёт текст варианта из строки списка: подсказка «рекомендую:»
// это пометка рекомендации, а не часть слова варианта.
function askPickLabel(text) {
  return String(text || "").replace(/\s+/g, " ").trim()
    .replace(/^рекомендую:\s*/, "").trim();
}

// askPickText сводит поддерево к словам. У настоящего DOM textContent уже
// собирает детей, а узел стенда держит только свой текст, и сверка по нему
// молчала бы на всём дереве. Обход идёт childNodes там, где они есть, и
// children там, где текст лежит в списке детей.
function askPickText(node) {
  if (!node) return "";
  const tag = String(node.tagName || "");
  if (node.nodeType === 3 || tag === "#text" || tag === "#TEXT") {
    return String(node.textContent || "");
  }
  let kids = node.childNodes;
  if (!kids || !kids.length) kids = node.children;
  if (!kids || !kids.length) return String(node.textContent || "");
  let out = "";
  for (let i = 0; i < kids.length; i++) out += askPickText(kids[i]);
  return out;
}

// askPickWanted собирает галочки из признака: имя развилки и номер варианта
// берутся оттуда, а не из текста реплики.
function askPickWanted(ask) {
  const out = [];
  for (const step of askCardSteps(ask)) {
    const fork = step.fork || "";
    if (!fork) continue;
    (step.options || []).forEach((opt, i) => {
      const scenario = step.scenario;
      out.push({ fork, multi: step.multi, snapshot: scenario ? scenario.snapshot : step.snapshot, num: i + 1, label: askPickLabel(opt.text), scenario,
        id: scenario && scenario.ids[i] });
    });
  }
  return out;
}

// askPickMatch находит строки списка под варианты признака. Слово варианта
// сверяется после снятия пометки рекомендации; чужие нумерованные списки
// (план, раскладка кейсов) остаются нетронутыми. Полное совпадение всех
// wanted: частичный набор не считается находкой, иначе галочки разъезжаются
// по старой реплике с теми же словами (DK-1374, замечание 1 круга).
function askPickMatch(root, wanted) {
  const used = new Set();
  const out = [];
  for (const li of root.querySelectorAll("li")) {
    const label = askPickLabel(askPickText(li));
    for (let i = 0; i < wanted.length; i++) {
      const same = wanted[i].id ? label.startsWith(wanted[i].id + ". ") : wanted[i].label === label;
      if (used.has(i) || !wanted[i].label || !same) continue;
      used.add(i);
      out.push({ li, pick: wanted[i] });
      break;
    }
  }
  return out.length === wanted.length ? out : [];
}

// askPickHeads собирает головы вопроса. По ним панель находит свою реплику
// среди чужих списков с теми же словами вариантов.
function askPickHeads(steps) {
  return steps.map((step) => step.scenario ? "снимок сценариев: " + step.scenario.snapshot : String(step.text || "").split("\n")[0].trim())
    .filter(Boolean);
}

// askPickHost ищет реплику с головами текущего вопроса. Список вариантов из
// прошлого вопроса или из плана с теми же словами не подходит: галочки должны
// стоять на своём вопросе.
function askPickHost(feed, heads, key, record, repeatSince) {
  if (!heads.length) return null;
  const msgs = feed.querySelectorAll(".msg");
  for (let i = msgs.length - 1; i >= 0; i--) {
    const msg = msgs[i];
    if (record && (msg.classList.contains("askfb") || (record.hostKey && msg.dataset.messageKey !== record.hostKey))) continue;
    // При повторе того же вопроса его признак появляется раньше реплики.
    if (repeatSince) {
      const beforeRepeat = Date.parse(msg.dataset.messageTime) < repeatSince * 1000;
      if (beforeRepeat !== Boolean(record)) continue;
    }
    if (key && msg.dataset.choiceKey && msg.dataset.choiceKey !== key) continue;
    const text = askPickText(msg);
    if (heads.every((head) => text.includes(head))) return msg;
  }
  return null;
}

// askWhenWord печатает часы местные, день добавляется для вчерашнего вопроса.
function askWhenWord(sec) {
  if (!sec) return "";
  const at = sec * 1000;
  const d = new Date(at);
  const today = new Date();
  const sameDay = d.getFullYear() === today.getFullYear() && d.getMonth() === today.getMonth()
    && d.getDate() === today.getDate();
  const clock = clockWord(at);
  if (sameDay || !clock) return clock;
  return String(d.getDate()).padStart(2, "0") + "." + String(d.getMonth() + 1).padStart(2, "0") + " " + clock;
}

// askPickMeta печатает строку вопроса с задачей и временем (DK-1204). Без неё вопрос
// сессии, привязанной к соседней задаче, в чужом чате читается своим.
function askPickMeta(ask) {
  const when = askWhenWord(ask && ask.since);
  const who = ask && ask.task ? "вопрос по " + ask.task : "вопрос агента";
  return when ? who + ", спросил в " + when : who;
}

// askSameFormText собирает строки вопроса той же формы, каким их печатает
// taskctl decide --chat: строка с задачей и временем, голова развилки и
// пронумерованные варианты. Панель дописывает их текстом реплики при промахе
// копирования и при частичном совпадении.
function askSameFormText(steps, ask) {
  const parts = [askPickMeta(ask)];
  for (const step of steps) {
    if (step.scenario) {
      parts.push(step.scenario.block);
      continue;
    }
    const lines = [step.text || "заход спросил и ждёт"];
    (step.options || []).forEach((opt, i) => {
      const rec = /советует агент/.test(opt.desc || "");
      lines.push((i + 1) + ". " + (rec ? "рекомендую: " : "") + (opt.text || ""));
    });
    parts.push(lines.join("\n"));
  }
  return parts.join("\n\n");
}

// askPickFallback дописывает строки вопроса текстом той же формы в конец
// ленты: пузырь реплики, а не карточка и не плашка.
function askPickFallback(steps, ask) {
  const wrap = el("div", "msg askfb");
  const bb = el("div", "bb");
  bb.append(mdRender(askSameFormText(steps, ask), chatFeedAt()));
  wrap.append(bb);
  return wrap;
}

// askPickWire вешает галочки на строки вариантов и держит их, пока жив
// признак ожидания. Зовётся опросом вопроса и всякой перерисовкой ленты:
// синтетическая допись и отметки не переживают sync, а признак переживает.
// Поиск привязан к реплике с головой вопроса, и все wanted должны сесть на
// её строки списка; иначе панель дописывает строки той же формы и вешает
// галочки на них. Частичный набор на чужом списке не считается находкой.
function askPickWire(feed, ta, pick) {
  for (const selector of [".askresume", ".prepared-source", ".caskpick", ".attach-selection", ".askfb"]) {
    for (const old of feed.querySelectorAll(selector)) old.remove();
  }
  for (const li of feed.querySelectorAll(".casklit")) {
    li.classList.remove("casklit");
    li.onclick = null;
  }
  const history = (pick.history || []).filter((record) => record.confirmed);
  for (const host of feed.querySelectorAll(".msg")) {
    delete host.dataset.choiceKey;
    const record = history.find((record) => record.hostKey && record.hostKey === host.dataset.messageKey);
    if (record) host.dataset.choiceKey = askPickKey(record.ask);
  }
  pick.draft = String(ta.value || "");
  const active = pick.on && pick.ask;
  const activeKey = askPickKey(active);
  const repeated = new Set(history.filter((record) => active && !record.hostKey &&
    record.ask.since < active.since && askPickKey(record.ask, active.since) === activeKey));
  if (active) {
    const prepared = askCardSteps(active).find((step) => step.prepared || step.proposal);
    if (prepared) preparedPickWire(feed, pick, prepared.prepared || prepared.proposal);
    else askPickBuild(pick, askPickQuestion(feed, pick, active, null, repeated.size ? active.since : 0));
  }
  for (const record of history.reverse()) {
    askPickQuestion(feed, pick, record.ask, record, repeated.has(record) ? active.since : 0);
  }
  askPickRender(pick);
}

function askPickRecommended(step) {
  const ids = (step.options || []).flatMap((opt, i) => /советует агент/.test(opt.desc || "") ? [step.scenario ? step.scenario.ids[i] : String(i + 1)] : []);
  if (!step.scenario) return step.multi ? ids : ids.slice(0, 1);
  if (ids.length) return ids;
  const block = step.scenario.block || "";
  const head = block.slice(block.lastIndexOf("«" + step.fork + "»:"));
  const legacy = head.match(/;\s*рекомендую\s+(\d+(?:\s*,\s*\d+)*)\s*:/);
  return legacy ? legacy[1].split(",").map((pos) => step.scenario.ids[Number(pos.trim()) - 1]).filter(Boolean) : [];
}

function askPickDefaults(step) {
  return step.scenario && step.scenario.explicit ? step.scenario.current || [] : askPickRecommended(step);
}

function askPickKey(ask, since = ask?.since) {
  return ask ? JSON.stringify([ask.task, ask.tree, since, askCardSteps(ask).map((step) => [step.fork, step.scenario ? step.scenario.snapshot : step.snapshot])]) : "";
}

function askPickQuestion(feed, pick, ask, record, repeatSince) {
  const steps = askCardSteps(ask);
  const wanted = askPickWanted(ask);
  const key = askPickKey(ask);
  let host = askPickHost(feed, askPickHeads(steps), key, record, repeatSince);
  let hits = host && wanted.length ? askPickMatch(host, wanted) : [];
  if (!host || (wanted.length && !hits.length)) {
    // Исходная реплика может лежать в ещё не загруженной части истории.
    if (record) return [];
    host = askPickFallback(steps, ask);
    feed.append(host);
    hits = wanted.length ? askPickMatch(host, wanted) : [];
  } else {
    const meta = askPickMeta(ask);
    if (!askPickText(host).includes(meta)) {
      const line = el("div", "askmeta");
      line.append(mdRender(meta, chatFeedAt()));
      (host.querySelector(".bb") || host).append(line);
    }
  }
  host.dataset.choiceKey = key;
  if (!record) pick.hostKey = host.dataset.messageKey || "";
  // До первого ответа /ask в ленте может быть новый вопрос с тем же текстом.
  else if (pick.askReady && !record.hostKey && host.dataset.messageKey) {
    record.hostKey = host.dataset.messageKey;
    askPickSaveHostKey(pick.addr, record);
  }
  const marks = [];
  pick.choices = pick.choices || {};
  for (const hit of hits) {
    const step = steps.find((step) => step.fork === hit.pick.fork);
    const fork = hit.pick.fork;
    const selected = record ? (record.selection?.questions || []).find((q) => q.fork === fork)?.ids || []
      : Object.hasOwn(pick.choices, fork) ? pick.choices[fork] : askPickDefaults(step);
    const mark = el("input", "caskpick");
    mark.type = step.multi ? "checkbox" : "radio";
    mark.name = "chat-choice-" + key + "-" + fork;
    mark.disabled = Boolean(record);
    mark.setAttribute("aria-label", "Ответить «" + askPickWord(hit.pick) + "»");
    askPickMark(mark, selected.includes(hit.pick.id || String(hit.pick.num)));
    if (!record) mark.addEventListener("click", (ev) => {
      ev.stopPropagation();
      const on = step.multi ? !mark.classList.contains("on") : true;
      if (!step.multi) for (const own of marks) if (own.pick.fork === fork) askPickMark(own.mark, false);
      askPickMark(mark, on);
      pick.choices[fork] = marks.filter((own) => own.pick.fork === fork && own.mark.classList.contains("on")).map((own) => own.pick.id || String(own.pick.num));
      askPickBuild(pick, marks);
    });
    hit.li.classList.add("casklit");
    hit.li.onclick = record ? null : (ev) => {
      if (ev.target.closest("a,button,input")) return;
      mark.click();
    };
    hit.li.prepend(mark);
    marks.push({ mark, pick: hit.pick });
  }
  return marks;
}

function askPickRemember(pick, selection) {
  if (!pick.ask) return;
  const key = askPickKey(pick.ask);
  pick.history = (pick.history || []).filter((record) => askPickKey(record.ask) !== key);
  pick.history.push({ ask: pick.ask, selection, hostKey: pick.hostKey, confirmed: false });
  askPickSave(pick.addr, pick);
}

function askPickConfirm(pick, selection) {
  const record = (pick.history || []).slice().reverse().find((record) => sameSelection(record.selection, selection));
  if (!record) return;
  record.confirmed = true;
  if (askPickKey(record.ask) === askPickKey(pick.ask)) {
    pick.on = false;
    pick.selection = null;
    pick.choices = {};
  }
  askPickSave(pick.addr, pick);
}

// Плашка запертого вопроса (DK-1300, случай 03): журнал уведомителя запер
// вопрос, а разбор снимка панели варианты не собрал. Молчание здесь
// неотличимо от штатной работы, поэтому бокс гаснет только без запертости:
// плашка называет случай, держит слово причины и ведёт к блоку вопроса, а
// пока блок не собрался, говорит, чем ответить и что будет с репликой.
function paintAskStuck(box, stuck) {
  const head = el("div", "caskh");
  head.append(el("b", "", "Клиент ждёт разрешения"));
  box.replaceChildren(head);
  box.append(el("div", "caskhint", stuck));
  box.append(el("div", "casks",
    "Запертый вопрос, которого снимок панели не собрал: признак запертости стоит по журналу уведомителя, а вариантов снимок не дал."));
  box.append(el("div", "casks",
    "Свободная реплика никуда не теряется: она встанет в очередь и уедет в окно сразу после ответа на вопрос."));
  box.append(el("div", "casks",
    "Отвечайте в блоке вопроса панели, когда он соберётся здесь; если блок не появился, ответьте в окне клиента сами."));
}

function paintClientAsk(project, st, box, ask, again, ta, pick, stuck) {
  // Блок пересобирается только тогда, когда снимок и правда сменился: опрос
  // ходит по кругу, и сборка на каждый заход стирала бы набранное в поле
  // своего ответа и мигала бы на ровном месте.
  const sign = (ask ? JSON.stringify(ask) : "") + (stuck ? "|" + stuck : "");
  if (box.dataset.ask === sign) return;
  box.dataset.ask = sign;
  // Занятость прошлого вопроса снимается вместе с его снимком: класс вешает
  // отправка ответа, а снять его некому, и следующий вопрос того же захода
  // стоял приглушённым и без нажатий до перезагрузки страницы (живой случай
  // в чате груминга).
  box.classList.remove("busy");
  // Вопрос помощника askpass идёт до общей проверки на варианты: у него их
  // нет вовсе, поле пароля не вариант, и раньше этой строки его смахнул бы
  // guard пустых options ниже.
  if (ask && ask.kind === "askpass") {
    box.hidden = false;
    paintAskpassAsk(project, st, box, ask);
    return;
  }
  // Вопрос агента идёт текстом в ленте (DK-1374): отдельной карточки над
  // полем ввода нет, галочки висят при строках вариантов (askPickWire), а
  // бокс над полем остаётся пустым и скрытым.
  if (ask && ask.kind === "agent") {
    box.hidden = true;
    box.replaceChildren();
    return;
  }
  if (!ask || !(ask.options || []).length) {
    // Запертость без разобранного вопроса это не пустой экран, а повод
    // показать плашку состояния в том же боксе (DK-1300, случай 03): иначе
    // человек видит тишину, неотличимую от штатной работы, а слова подсказки
    // вели бы к блоку, которого нет.
    if (stuck) {
      box.hidden = false;
      paintAskStuck(box, stuck);
      return;
    }
    box.hidden = true;
    box.replaceChildren();
    return;
  }
  box.hidden = false;
  const head = el("div", "caskh");
  head.append(el("b", "", "Клиент ждёт ответа"));
  box.replaceChildren(head);
  // Заголовок по-русски, а вопрос с вариантами идут словами клиента, и на этом
  // стыке легко принять чужой текст за наш. Строка под заголовком называет, кто
  // спрашивает, и говорит главное: пока ответа нет, сессия стоит.
  box.append(el("div", "caskhint",
    "Спрашивает сам клиент, своими словами. Пока ответа нет, он не делает ни хода."));

  // Отправка чего угодно в клиент: пока она идёт, блок не гаснет и не
  // подменяется словами «ждём клиента», а только перестаёт слушать нажатия.
  // Прежде блок стирался на каждый ответ, и это читалось перезагрузкой.
  let busy = false;
  const send = async (order) => {
    if (busy) return false;
    busy = true;
    box.classList.add("busy");
    try {
      const r = await api(chatsURL(st.project || project) + "/" +
        encodeURIComponent(st.sid) + "/ask", { method: "POST", body: order });
      if (!r.ok) sayResult(r.body.error || "ответ не ушёл", true);
      else if (r.body.message) sayResult(r.body.message, false);
      return r.ok;
    } finally {
      busy = false;
      box.classList.remove("busy");
    }
  };
  // После ответа панель перечитывает снимок и рисует блок заново по месту.
  const afterMove = (ok) => {
    if (ok) setTimeout(() => { again().catch(console.error); }, ASK_MOVE);
  };

  box.append(el("div", "casks", ask.text || ""));
  // Варианты идут списком, каждый своей строкой: слова, а пояснение клиента
  // второй строкой мельче.
  const list = el("div", "casklist");
  (ask.options || []).forEach((opt, i) => {
    list.append(askOptLine(opt, () => {
      send({ option: i + 1 }).then(afterMove).catch(console.error);
    }));
  });
  box.append(list);
}

// Отметки при строках вариантов (DK-864, форма DK-1374). Галочка стоит при
// строке варианта в ленте, и слова реплики для этого не спрашивают. Отвечает
// человек обычной репликой: отметка дописывает строку ответа в поле ввода,
// снятая её оттуда убирает, а отправляет обычная кнопка чата. Ответ уезжает
// той же дорогой, что всякая другая реплика, и признак ожидания снимает та же
// ручка ответа.

// askPickSaid собирает строку ответа из отмеченного: «печать 1, ответ 3». Тот
// же вид разбирает taskctl decide --answer.
function askPickSaid(marks, touched) {
  const parts = [];
  const groups = new Map();
  for (const own of marks) {
    if (own.pick.scenario && touched === false) continue;
    if (own.pick.scenario && !groups.has(own.pick.fork)) groups.set(own.pick.fork, []);
    if (!own.mark.classList.contains("on")) continue;
    if (own.pick.scenario) groups.get(own.pick.fork).push(own.pick.id);
    else parts.push(askPickWord(own.pick));
  }
  for (const [fork, ids] of groups) parts.push(ids.length ? fork + " " + ids.join(", ") : "ничего");
  return parts.join(groups.size ? "; " : ", ");
}

// askPickWord это кусок ответа про одну развилку: её имя и номер варианта.
function askPickWord(pick) {
  return pick.fork + " " + (pick.id || pick.num);
}

// askPickPut держит строку ответа в поле ввода рядом с тем, что человек
// написал сам: отметка её дописывает, снятая убирает. Своей отправки у галочек
// нет, реплику шлёт обычная кнопка чата.
function askPickPut(ta, state, said) {
  state.put = "";
  state.draft = ta.value;
}

function askPickInput(state, text) { state.draft = text; askPickRender(state); }

function askPickBuild(pick, marks) {
  const questions = [];
  let recommended = true;
  for (const step of askCardSteps(pick.ask)) {
    if (!step.fork || !(step.options || []).length) continue;
    const selected = marks.filter((own) => own.pick.fork === step.fork && own.mark.classList.contains("on"));
    if (!step.scenario && !selected.length) continue;
    const ids = selected.map((own) => own.pick.id || String(own.pick.num));
    const defaults = askPickRecommended(step);
    if (ids.length !== defaults.length || ids.some((id) => !defaults.includes(id))) recommended = false;
    questions.push({ fork: step.fork, snapshot: step.scenario ? step.scenario.snapshot : step.snapshot,
      ids, labels: selected.map((own) => own.pick.label) });
  }
  pick.selection = questions.length ? { task: pick.ask.task, tree: pick.ask.tree, questions } : null;
  pick.recommended = recommended;
  askPickSave(pick.addr, pick);
  askPickRender(pick);
}

function askPickRender(pick) {
  if (!pick.send) return;
  const bundle = pick.proposalDraft;
  const choosing = Boolean(pick.on && (pick.selection || bundle));
  const defaults = bundle && bundle.shown.sources.every((source) => (source.proposals || []).length &&
    source.proposals.every((p) => bundle.decisions.some((d) => d.source === source.source && d.proposal === p.id && d.revision === p.revision && d.action === "accept")));
  const recommendation = choosing && !String(pick.draft || "").trim() && (bundle ? defaults : pick.recommended);
  let caption = pick.send.querySelector(".choice-caption");
  if (!caption) {
    caption = el("span", "choice-caption");
    pick.send.replaceChildren(caption);
  }
  if (pick.runPending) caption.textContent = "Проверить запуск";
  else caption.textContent = choosing ? String(pick.draft || "").trim() ? "Выбрать и обсудить" : recommendation ? "По рекомендации" : "Мой вариант" : pick.start ? "Начать работу" : "Отправить";
  const border = pick.send.querySelector(".choice-border");
  if (choosing && !border) {
    const ring = el("span", "choice-border");
    ring.setAttribute("aria-hidden", "true");
    pick.send.append(ring);
  } else if (!choosing && border) border.remove();
  pick.send.classList.toggle("choice-send", choosing);
  pick.send.classList.toggle("choice-recommended", recommendation);
}

function selectionMessage(text) {
  const prefix = "Ответ с вложением панели: ";
  if (!String(text).startsWith(prefix)) return null;
  try {
    const value = JSON.parse(String(text).slice(prefix.length));
    if (value.version === 1 && typeof value.text === "string" && (!value.selection || Array.isArray(value.selection.questions))) return value;
  } catch (err) {}
  return null;
}

// Ответ с выбором и без слов рисуется в ленте пузырём со словами, а не пустотой
// (DK-1565): пустой пузырь с одной подписью доставки читался потерей ответа.
// Провод по-прежнему уходит с пустым text, и слова живут только на рисовании:
// свой вариант перечисляется отметками той же формы, какой их собирает
// askPickSaid, а у рекомендации слово кнопки вспоминается по самому выбору.

const SELECTION_SAID_STORE = "devkit.selectionsaid";

function selectionSay(selection) {
  const parts = [];
  for (const q of (selection && selection.questions) || []) {
    parts.push((q.ids || []).length ? q.fork + " " + q.ids.join(", ") : "ничего");
  }
  return parts.join("; ");
}

// Слово кнопки рекомендации не восстановить по самому выбору: рекомендованность
// в провод не едет, а снимок вопроса после ответа закрыт. Поэтому нажатая
// кнопка запоминается в местном хранилище тем же ключом, каким сверяется
// выбор, и перезагрузка страницы слов в ленте не меняет.
function selectionSaidRead(selection) {
  try {
    const said = JSON.parse(localStorage.getItem(SELECTION_SAID_STORE) || "[]");
    const key = selectionIdentity(selection);
    const hit = said.find((row) => row && row[0] === key);
    return hit ? hit[1] : "";
  } catch (err) {}
  return "";
}

function selectionSaidWrite(selection, words) {
  const key = selectionIdentity(selection);
  if (!key || !words) return;
  let said;
  try { said = JSON.parse(localStorage.getItem(SELECTION_SAID_STORE) || "[]"); } catch (err) { said = []; }
  if (!Array.isArray(said)) said = [];
  said = said.filter((row) => row && row[0] !== key);
  said.unshift([key, words]);
  try { localStorage.setItem(SELECTION_SAID_STORE, JSON.stringify(said.slice(0, 50))); } catch (err) {}
}

// Слова пузыря для реплики с выбором: пустой text заменяется следом ответа,
// непустый остаётся собой.
function selectionWords(text, selection) {
  if (String(text || "").trim() || !selection) return text;
  return selectionSaidRead(selection) || selectionSay(selection);
}

function askPickRead(addr) {
  try { return JSON.parse(localStorage.getItem("devkit.askdraft." + addr) || "null") || {}; }
  catch (err) { return {}; }
}

function askPickSave(addr, pick) {
  const key = "devkit.askdraft." + addr;
  try {
    if (!pick || (!pick.selection && !pick.proposalDraft && !(pick.history || []).length && !Object.keys(pick.choices || {}).length)) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify({ on: pick.on, ask: pick.ask, selection: pick.selection, choices: pick.choices, history: pick.history, recommended: pick.recommended,
      put: pick.put, putStart: pick.putStart, selected: pick.selected, ordinary: pick.ordinary, touched: pick.touched, proposalDraft: pick.proposalDraft }));
  } catch (err) {}
}

// У другой вкладки к этому моменту может быть более свежий ответ или черновик.
function askPickSaveHostKey(addr, record) {
  const saved = askPickRead(addr);
  const key = askPickKey(record.ask);
  const entry = (saved.history || []).find((entry) => entry.confirmed && askPickKey(entry.ask) === key &&
    sameSelection(entry.selection, record.selection));
  if (!entry || entry.hostKey) return;
  entry.hostKey = record.hostKey;
  try { localStorage.setItem("devkit.askdraft." + addr, JSON.stringify(saved)); } catch (err) {}
}

// askPickMark ставит и снимает саму отметку: вид её и слово для чтения с
// экрана меняются вместе, порознь они разошлись бы.
function askPickMark(mark, on) {
  mark.classList.toggle("on", on);
  mark.checked = Boolean(on);
  mark.setAttribute("aria-checked", on ? "true" : "false");
}

// Какой разговор сейчас стоит в панели: «проект|адрес».
let chatOpen = "";

let chatFill = null;

function repaintChat() {
  chatOpen = "";
  return refresh();
}

async function paintChat(project, addr, board, works, created) {
  // Адрес мог приехать с проектом внутри: так его собирает раздел «Агенты»,
  // у которого своего проекта нет. Доска тогда чужая, и брать её из кэша
  // экрана нельзя.
  if (addr && String(addr).includes(CHAT_PROJ_SEP)) {
    const parts = chatAddrParts(project, addr);
    if (parts.project !== project) board = null;
    project = parts.project;
    addr = parts.addr;
  }
  // Полоска возврата живёт тем же обходом, что и панель: она и есть её след
  // на экране, пока экран отдан переходу.
  paintChatBack();
  const panel = document.getElementById("cpanel");
  const pin = document.getElementById("cpin");
  const side = document.getElementById("clist");
  if (side) {
    // Колонки со списком разговоров больше нет: список это выпадающий список в
    // шапке окна, а узел разметки остаётся пустым, чтобы не трогать её ради POC.
    side.hidden = true;
    side.replaceChildren();
  }
  if (!panel || !pin) return;
  // Разговор общий по машине, и по sid он один и тот же, с какого проекта на
  // доске на него ни смотри: смена проекта в шапке меняет доску под панелью, а
  // саму панель не трогает вовсе. Пока проект стоял в ключе, тот же чат
  // считался другим, панель пересобиралась и содержимое пропадало (регресс
  // общего списка разговоров). Проект остаётся в ключе только у адресов, без
  // него ничего не значащих: новый чат, чат задачи и общий чат доски заводятся
  // на доске проекта.
  const ownAddr = addr && !chatIsNew(addr) && !chatIsTask(addr) && addr !== CHAT_BOARD;
  const key = (ownAddr ? "sid" : project) + "|" + (addr || "");
  if (!addr || !project) {
    if (chatOpen) {
      closeChatLive();
      chatDropShut();
      chatOpen = "";
      chatSlotShow("");
    }
    // Закрытая панель никого не заглушает: молчат уведомления только того
    // разговора, который человек видит.
    chatShown = { project: "", sid: "", task: "" };
    panel.hidden = true;
    return;
  }
  putChatWidth(chatWidth());
  panel.hidden = false;
  if (chatOpen === key) return;
  closeChatLive();
  chatDropShut();
  chatFill = null;
  chatOpen = key;
  const gen = chatGen;
  // Плашка ожидания только у пустой панели: пришивание нового чата и
  // переключение диалога держат прежнее содержимое до готового нового, иначе
  // между ними мигал пустой «чат открывается...» (снимок пользователя).
  // Отклик при этом виден в тот же ход (его сторожит замер poc_bench_chat):
  // над прежним разговором встаёт строка перехода, а не пустота вместо него.
  // Возврат в уже открытый разговор виден сразу: готовый узел показывается
  // тем же ходом, без похода в сеть за состоянием. Свежесть догоняет ниже,
  // обычной сборкой, и меняет начинку того же слота.
  const kept = chatPool.get(key);
  if (kept && !kept.moved) {
    // Возврат в открытый разговор окончателен: готовый узел показывается тем
    // же ходом, и пересборки за ним не идёт. Заново поднимаются только живые
    // потоки панели, а дельта ленты дописывается в тот же список по ключам.
    // Прежде следом ехала полная пересборка, и панель мигала дважды на одно
    // нажатие (жалоба пользователя).
    chatSlotShow(key);
    panel.classList.remove("cload");
    if (kept.arm) {
      chatShown = Object.assign({ project: "", sid: "", task: "" }, kept.shown || {});
      kept.arm(true);
      // Кольцо поднимается тем же возвратом: его опрос умер вместе с chatLive
      // уходящего разговора, и заново его никто не поднимал.
      if (kept.ringArm) kept.ringArm();
      // Список разговоров слота помнит прошлую сборку, а сосед родился или
      // закрылся мимо вкладки. Перечитка начинается сама, тем же окном, и
      // ложится в состояние слота, пока человек ведёт курсор к шапке: первый
      // взгляд на список тогда видит настоящий состав, а не память вкладки
      // (жалоба пользователя с шагами).
      if (kept.st) chatLoadWindow(kept.st.project, kept.st, kept.st.days).catch(console.error);
      return;
    }
  } else if (!chatPool.size) {
    // Плашка ожидания только у пустой панели: разговор правда поднимается
    // впервые, и показать вместо него нечего.
    pin.replaceChildren(el("div", "empty", "чат открывается..."));
  } else {
    // Переход в ещё не открытый разговор: прежнее содержимое стоит до готового
    // нового, а о ходе говорит полоска над панелью. Словами тут больше не
    // говорят: надпись об открытии мелькала поверх живого разговора и врала
    // там, где переход шёл тем же ходом (жалоба пользователя).
    panel.classList.add("cload");
  }
  const rows = created ? created.board : board || await chatBoardOf(project);
  const st = await chatState(created?.entry.project || project, addr, rows, works, created);
  if (gen !== chatGen) return;
  // Ручки разговора живут при его собственном проекте: транскрипт ищется по
  // дереву проекта, и лента чужого разговора, спрошенная у соседней доски,
  // отвечала пустотой. Доска под панелью при этом остаётся той, что выбрана в
  // шапке.
  project = st.project || project;
  chatShown = { project, sid: st.sid || "", task: st.task || "" };
  // Открытый чат закрепляется за задачей: следующее открытие панели с её
  // экрана вернёт этот же чат, а не первый из списка.
  if (st.task && st.sid) chatTaskLastSet(st.task, st.sid);
  const head = chatHead(project, st);
  const slot = chatSlotPut(pin, key, [head, chatPanel(project, st, head.ringWorking)]);
  panel.classList.remove("cload");
  // Разговор, заведённый только что: курсор стоит в поле ввода. Открытый
  // прежний разговор фокуса не получает, его открывают и читать.
  chatSayFocusFresh(st);
  // Слот помнит, чем поднять своё живое, что в нём стоит и каким состоянием
  // он собран: возврат в этот разговор обходится показом и подъёмом, без
  // похода в сеть за состоянием. Перечитка списка разговоров на возврате
  // берёт это же состояние и идёт в фон, не задерживая показ готового узла.
  slot.arm = chatArm;
  slot.ringArm = chatRingArm;
  slot.shown = chatShown;
  slot.st = st;
  chatArm = null;
  chatRingArm = null;
}

// Доска панели: над экранами, которые её не читают (накопитель, поиск, лента),
// строку задачи взять неоткуда, а по ней панель узнаёт цель и закрытую задачу.
// Ответ сервера кэширован по времени правки доски, и лишний заход дешёв.
async function chatBoardOf(project) {
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/board");
  return r.ok ? (r.body.board || {}) : {};
}

// Раздел «Черновики» (#проект/drafts): накопитель docs/tasks/drafts/ списком.
// Черновик не виден на доске, и без этого раздела записанная с телефона мысль
// лежит в файле, до которого с телефона не добраться. Разбор поднимает ту же
// механику, что и конвейер задачи: сессия агента с заказом груминга, после
// которого строка оказывается в Backlog. Сама запись со своим текстом, ходом
// разбора и исходом живёт экраном ниже: одно место лучше двух.
// Порядок накопителя на экране это дело экрана, а не утилиты: taskctl печатает
// записи по возрастанию ID, и груминг читает их этим порядком, а человек
// приходит за тем, что записал последним, и ждёт его первой строкой. Правит
// порядок шапка колонок, общая у трёх разделов доски (tblHead выше). Кнопка о
// двух положениях, стоявшая тут до POC, свою работу шапке и отдала: два
// порядка на всю карточку отвечали не на тот вопрос, а по важности записи
// список не строился вовсе.

// День записи одной строкой. У записи без строки «записан» поле written пустое,
// и день выводится из возраста, который taskctl меряет правкой файла: иначе
// записи с телефона собирались бы кучей в хвосте списка.
function draftDay(d) {
  if (d.written) return String(d.written);
  const days = Number(d.age_days);
  const at = new Date();
  at.setDate(at.getDate() - (Number.isFinite(days) ? days : 0));
  return at.toISOString().slice(0, 10);
}

// Номер записи из её ID: внутри одного дня он и решает порядок, потому что
// растёт по времени записи.
function draftNum(d) {
  const m = /(\d+)\s*$/.exec(String(d.id || ""));
  return m ? Number(m[1]) : 0;
}

// Уровень разбора числом: им и стоит колонка ранга. Записи без уровня
// приходят с пустым полем, и лежат они ниже всех названных при убывании и выше
// при возрастании, как и всякое отсутствие значения.
const DRAFT_PRIO_N = { high: 3, mid: 2, low: 1 };

function draftValue(d, col) {
  if (col === "rank") return DRAFT_PRIO_N[d.prio] || 0;
  if (col === "id") return draftNum(d);
  if (col === "title") return String(d.title || "");
  return draftDay(d);
}

function draftsSorted(drafts) {
  return tblSorted(drafts, "drafts", draftValue,
    (a, b, dir) => (draftNum(b) - draftNum(a)) * (dir === "asc" ? -1 : 1));
}

const GROOM_HINT = "«Грумить» поднимает сессию разбора: она доведёт " +
  "запись до строки Backlog либо снимет её с причиной. Ход разбора и его исход " +
  "видны на экране записи.";

// Исход записи (DK-1043): «грумить» оставляет заказ разбора прежним,
// «выполнить» дописывает ему хвост про продолжение выполнением, когда разбор
// кончится строкой на доске. Список из двух пунктов стоит рядом с кнопкой
// подъёма на форме новой записи и на экране самой записи, а подпись кнопки
// следует выбору. Умолчание «грумить», как и раньше.
const DRAFT_MODE_GROOM = "groom";
const DRAFT_MODE_RUN = "run";
const DRAFT_MODE_LABELS = [[DRAFT_MODE_GROOM, "грумить"], [DRAFT_MODE_RUN, "выполнить"]];

// draftModeVerb называет исход глаголом для подписи кнопки: «Грумить» или
// «Выполнить» на экране записи, «Сохранить и грумить» либо «Сохранить и
// выполнить» на форме новой записи.
function draftModeVerb(mode) {
  return mode === DRAFT_MODE_RUN ? "выполнить" : "грумить";
}

// afterOk это хэш экрана записи: заполнен со строки накопителя, до DK-286
// нажатие там уводило на общий экран агента, у которого нет ни текста
// записи, ни исхода разбора (LLD DK-328, «Отвергнутое»). С экрана самой
// записи afterOk не передают, там уже стоит экран этой работы.
async function groomDraft(project, id, afterOk, harness, tier, mode, effort) {
  sayResult("подъём груминга " + id + "...");
  const order = {};
  // Подписка едет только выбранная: пустое поле это «как раньше», и сервер
  // поднимает разбор подпиской по умолчанию.
  if (harness) order.harness = harness;
  // Ярус едет тем же телом: пустое поле это pro, и сверяет имя с раскладкой
  // машины сам сервер, как сверяет имя подписки.
  if (tier) order.tier = tier;
  // Исход едет только на «выполнить»: пустое поле и «грумить» это прежнее
  // поведение, и сервер сам читает его как groom (DK-1043).
  if (mode === DRAFT_MODE_RUN) order.mode = mode;
  // Глубина размышления едет тем же правилом, что у запуска задачи: пустое
  // поле это вердикт, ручной выбор перебивает его на один подъём.
  if (effort) order.effort = effort;
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/drafts/" + encodeURIComponent(id) + "/groom",
    { method: "POST", body: order });
  const said = r.body.message || r.body.error || "";
  // Имя поднятой сессии остаётся следом: по нему моргает кнопка чата записи,
  // пока разбор идёт, а пустая панель, открытая по этой записи, ждёт ту же
  // сессию и переезжает на неё, как только та назовётся в реестре. Без следа
  // панель молчала до перезагрузки страницы (живой случай пользователя).
  if (r.ok && r.body.session) {
    markRunLive(project, id, r.body.session);
    if (r.body.way === "appserver") {
      if (chatHere(project, id)) switchChat(r.body.session);
    } else {
      chatSewHere(project, id, r.body.session);
    }
  }
  if (r.ok && afterOk) {
    await goKeepingResult(afterOk);
    sayResult(said, false);
    return true;
  }
  sayResult(said, !r.ok);
  return r.ok;
}

// Выбор черновиков под разбор: отметки в строках, запуск один на выбранное.
// Прежде кнопка груминга стояла в каждой строке, и разбирать
// накопитель приходилось по одной записи, а нажатие всплывало до обработчика
// строки и уводило на экран записи вместо запуска (решение пользователя).
// Память живёт экраном: уход с накопителя её очищает, потому что выбор это
// намерение сейчас, а не настройка.
const draftPick = new Set();
// Перерисовка полосы запуска: её зовёт всякая правка выбора. Ставится она
// самой полосой, а до первой отрисовки её нет.
let draftBarPaint = null;
// Отрисовка отметки в строке, по одной на запись. Своё нажатие строка рисует
// сама, но снятие выбора приходит со стороны (после запуска разбора), и без
// этой памяти отметки оставались бы гореть при пустом выборе.
const draftPickSays = new Map();
function draftPickSet(id, on) {
  if (on) draftPick.add(id);
  else draftPick.delete(id);
  const say = draftPickSays.get(id);
  if (say) say();
  if (draftBarPaint) draftBarPaint();
}

function draftPickClear() {
  const was = [...draftPick];
  draftPick.clear();
  for (const id of was) {
    const say = draftPickSays.get(id);
    if (say) say();
  }
  if (draftBarPaint) draftBarPaint();
}

// Полоса запуска разбора: одна кнопка на выбранное и поле модели рядом с ней.
// Пока ничего не отмечено, кнопки нет вовсе: гашеная кнопка отвечала на вопрос,
// которого никто не задавал, а что отметки бывают, говорит подпись рядом
// (решение пользователя). Подтверждение выбранных подготовленных задач стоит
// той же полосой: выбор наверху один, и действия выбора живут рядом с ним
// (DK-1564, утверждённый макет).
function draftRunBar(project, works, prepared) {
  const bar = el("div", "nbar");
  draftRunBarFill(bar, project, works, prepared);
  return bar;
}

// Модель разбора живёт экраном, а не полосой: полоса пересобирается на всякую
// отметку в списке, и выбор возвращался бы к умолчанию на каждое нажатие.
let draftModel = "";
// Глубина разбора живёт рядом с моделью и едет всей пачке: пачка это один
// запуск, и уровень у неё один. Пусто едет вердиктом, как было.
let draftEffort = "";

// Плоская лестница моделей машины: подписка с ярусом развёрнуты в имя модели.
// Собирается она из той же раскладки (agentctl harness), которой живёт выбор
// подписки у запуска задачи: своего перечня имён у дашборда нет ни одного, и
// новая подписка появляется в выборе сама. Повторы имени внутри подписки
// отсеиваются: у второй подписки верхние ярусы сложены одной моделью, и две
// одинаковые строки в списке читались бы ошибкой.
function modelLadder() {
  const out = [];
  for (const h of harnesses()) {
    const seen = [];
    for (const m of h.models || []) {
      if (!m.model || seen.includes(m.model)) continue;
      seen.push(m.model);
      out.push({ model: m.model, tier: m.tier || "", harness: h.name,
        levels: m.levels || [], pin: Boolean(h.default) && m.tier === RUN_TIER });
    }
  }
  return out;
}

// Чем поедет разбор: выбранное имя, а без выбора модель подписки по умолчанию
// на ярусе RUN_TIER. Наружу едут подписка и ярус, как ехали раньше: ручка
// разбора имени модели не знает вовсе, и знать ей его незачем.
function modelLadderPick(name) {
  const list = modelLadder();
  return list.find((m) => m.model === name) || list.find((m) => m.pin) || list[0] || null;
}

function draftRunBarFill(bar, project, works, prepared) {
  // Перерисовка полосы это её собственное дело: отметка в строке зовёт её через
  // draftBarPaint, не трогая список.
  draftBarPaint = () => { draftRunBarFill(bar, project, works, prepared); };
  const picked = [...draftPick];
  if (!picked.length) {
    bar.replaceChildren(el("span", "hint",
      "Отметьте записи для разбора. Подготовленный разбор подтверждается на форме черновика."));
    return;
  }
  const grp = el("span", "grun");
  // Число стоит в самой подписи: подтверждения перед подъёмом больше нет, и
  // сказать, сколько сессий встанет, надо на кнопке.
  const btn = el("button", "btn btn-sm btn-acc", "Грумить (" + picked.length + ")");
  withTip(btn, GROOM_HINT);
  let groomMenu = null;
  const lift = () => {
    // Кнопка гаснет на время подъёма: пачка идёт по одной сессии, и второе
    // нажатие подняло бы их дважды. Прежде тут стояло подтверждение карточкой,
    // а исходная кнопка оставалась доступной поверх открытого вопроса
    // (замечание пользователя по снимку).
    btn.disabled = true;
    const now = modelLadderPick(draftModel);
    const depth = draftEffort;
    // Глубина разбора выбиралась на одну пачку: следующая едет вердиктом.
    draftEffort = "";
    if (groomMenu) groomMenu.reset();
    Promise.resolve(draftGroomStart(project, works,
      now ? now.harness : "", now ? now.tier : "", depth))
      .catch(console.error).finally(() => { btn.disabled = false; });
  };
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    lift();
  });
  grp.append(btn);
  // Меню модели и глубины у груминга то же, что у запуска задачи (DK-1570):
  // стрелка открывает строки лестницы и ползунок, прежнего селекта модели
  // рядом с кнопкой больше нет. Модель живёт экраном, как жила, а глубина
  // едет всей пачке: пачка это один запуск, и уровень у неё один.
  const wrap = el("span", "split");
  wrap.append(btn);
  const pop = el("div", "hpop");
  pop.hidden = true;
  let held = null;
  let shut = () => {};
  groomMenu = runPickBody(pop, {
    // Разбор черновика это форма записи: переключатель «Автоматически» есть и
    // тут. Вердикта pick у черновика нет, и пара машины это умолчание лестницы,
    // то есть ровно та, которой пачка пошла бы без выбора человека.
    auto: true,
    now: modelLadderPick(draftModel),
    onModel: (m) => { draftModel = m ? m.model : ""; },
    getEffort: () => draftEffort,
    onEffort: (lv) => { draftEffort = lv; },
  });
  const more = el("button", btn.className + " more2");
  more.append(el("span", "car"));
  more.setAttribute("aria-label", "Выбрать модель и глубину");
  more.setAttribute("aria-expanded", "false");
  withTip(more, "Выбрать модель и глубину размышления разбора");
  shut = () => {
    pop.hidden = true;
    more.setAttribute("aria-expanded", "false");
    held = null;
  };
  more.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (!pop.hidden) {
      popupDrop(held);
      shut();
      return;
    }
    popupsShut(null);
    pop.hidden = false;
    more.setAttribute("aria-expanded", "true");
    held = popupHold(pop, shut);
    pop.classList.toggle("up", noRoomBelow(more));
    popFit(more, pop);
  });
  wrap.append(more, pop);
  grp.append(wrap);
  bar.replaceChildren(grp, el("span", "hint", "Выбрано " + picked.length + " " +
    plural(picked.length, "запись", "записи", "записей") +
    ", каждая запись пойдёт своим разговором."));
}

// Подъём разбора на выбранные записи. Подтверждения перед ним нет: выбор
// отметками это и есть осознанное действие человека, а второй вопрос поверх
// него он назвал лишним. Записи, у которых разбор уже идёт, пропускаются, а не
// роняют пачку отказом, и сказано про них строкой итога.
async function draftGroomStart(project, works, harness, tier, effort) {
  const picked = [...draftPick];
  if (!picked.length) return 0;
  // Идущий разбор тут судится живой работой, а не памятью подъёма: память
  // живёт четверть часа и после умершей сессии, и повторный разбор той же
  // записи она запирала бы на всё это время. Кнопке чата память нужна ровно
  // затем, чтобы моргать между нажатием и первым ходом сессии, а воротам
  // пачки нужна правда о tmux.
  const going = picked.filter((id) => Boolean(workBusy(id, works)));
  const checked = await Promise.all(picked.filter((id) => !going.includes(id)).map(async (id) => {
    const r = await api("/api/projects/" + encodeURIComponent(project) + "/drafts/" + encodeURIComponent(id));
    return { id, ready: r.ok && (!r.body.groomed || r.body.groom_error || Number(r.body.ideas_undecided) > 0) };
  }));
  const todo = checked.filter((d) => d.ready).map((d) => d.id);
  const quiet = checked.filter((d) => !d.ready).map((d) => d.id);
  if (!todo.length) {
    sayResult("Поднимать нечего: разбор уже идёт, нет новых мыслей либо запись недоступна (" +
      [...going, ...quiet].join(", ") + ")", true);
    return 0;
  }
  return draftGroomRun(project, todo, harness, tier, effort, going, quiet);
}

// Подъём идёт по одной сессии: ручка разбора поднимает свою, и слать их разом
// значило бы драться за один и тот же tmux-замок.
async function draftGroomRun(project, ids, harness, tier, effort, skipped, quiet) {
  let done = 0;
  const bad = [];
  for (const id of ids) {
    // afterOk тут пустой: пачка остаётся на накопителе, уводить её на экран
    // одной записи некуда.
    if (await groomDraft(project, id, "", harness, tier, "", effort)) done += 1;
    else bad.push(id);
  }
  draftPickClear();
  // Итог одной строкой, как у запуска задачи: сколько поднялось, что
  // пропущено и что не поднялось вовсе.
  const skip = skipped || [];
  sayResult("поднято " + done + " " + plural(done, "сессия", "сессии", "сессий") +
    " разбора" +
    (skip.length ? ", пропущено " + skip.length + " с идущим разбором: " + skip.join(", ") : "") +
    (quiet && quiet.length ? ", без новых мыслей или недоступно: " + quiet.join(", ") : "") +
    (bad.length ? ", не поднялось: " + bad.join(", ") : ""), bad.length > 0);
  await refresh();
  return done;
}

// DRAFT_PRIO переводит уровень разбора в слово чипа: имя уровня латиницей
// живёт в поле prio ответа taskctl, а экран накопителя говорит по-русски, тем
// же словом, каким уровень стоит в файле черновика и в draft list.
const DRAFT_PRIO = { high: "высокий", mid: "средний", low: "низкий" };

// Строка накопителя ведёт на экран записи, а разбор запускается не из неё:
// накопитель разбирают пачкой, и отметка выбора стоит в строке, а кнопка
// запуска одна над списком (LLD DK-328, решение пользователя).
// draftRowState называет состояние записи по факту, а не по полю файла: разбор
// идёт, если жива его сессия, ждёт ответа, если разговор спросил и молчит, а во
// без новых мыслей запись разобрана, остальные ждут разбора (DK-1564).
function draftRowState(d, works) {
  if (draftGrooming(works, d.id)) return "в разборе";
  if (d.waiting) return "ждёт ответа";
  if (d.groom_error) return "ошибка разбора";
  if (d.groomed && Number(d.ideas_undecided) === 0) return "разобран";
  return "ждёт разбора";
}

function draftRow(project, d, typeTitles, works) {
  const row = freshMark(el("tr", "dsrow clicky"), d.id);
  // Отметка выбора это кнопка, а не флажок браузера: палец попадает в неё
  // целиком, а состояние читается с самой кнопки, а не с её начинки.
  const pick = el("button", "dpick" + (draftPick.has(d.id) ? " on" : ""));
  pick.type = "button";
  pick.append(el("span", "dbox"));
  const pickSay = () => {
    const on = draftPick.has(d.id);
    pick.classList.toggle("on", on);
    pick.setAttribute("aria-pressed", on ? "true" : "false");
    withTip(pick, on ? "Снять выбор с " + d.id : "Выбрать " + d.id + " для разбора");
    pick.setAttribute("aria-label", "Выбрать " + d.id + " для разбора");
  };
  pickSay();
  draftPickSays.set(d.id, pickSay);
  pick.addEventListener("click", (ev) => {
    ev.stopPropagation();
    draftPickSet(d.id, !draftPick.has(d.id));
    pickSay();
  });
  const { cell: impc, box: imp } = tblCell("dimp");
  imp.append(pick);
  row.append(impc);
  row.append(el("td", "id", d.id));
  // Заголовок записи режется той же кромкой, что и заголовок строки доски, и
  // подсказка с полным текстом тут нужна ровно так же: длинную мысль с
  // телефона иначе не прочитать, не заходя внутрь (замечание пользователя).
  // Живёт он в своей ячейке вместе с приписками: колонка названия растёт по
  // наведению, и приписки обязаны ехать вместе с ней, а не стоять поодаль.
  const { cell: ttc, box: tt } = tblCell("dtt");
  tt.append(withFull(el("span", "st", d.title || ""), d.title || ""));
  const chips = [];
  // Дата возврата стоит в той же приписке: пометка в файле одна, и вилкой
  // «отложен» с датой и «отложен» без неё список разбирался бы хуже, чем файл.
  if (d.deferred) {
    chips.push(el("span", "chip", "отложен " + d.deferred + (d.deferred_until ? " до " + d.deferred_until : "")));
  }
  if (chips.length) {
    const box = el("span", "rchips");
    for (const chip of chips) box.append(chip);
    tt.append(box);
  }
  row.append(ttc);
  row.append(el("td", "dtype", typeTitles[d.type] || d.type || ""));
  // Ранг записи это её уровень разбора словом: числа у записи до разбора нет,
  // а уровень грубый и на глаз, и колонка называет его тем же словом, каким
  // его назначает команда.
  row.append(el("td", "drank", d.prio ? (DRAFT_PRIO[d.prio] || d.prio) : ""));
  // Цены у записи нет до заведения строки: колонка стоит общая на обе секции и
  // молчит пустой ячейкой, а не пропадает.
  row.append(el("td", "dsize", ""));
  const state = el("td", "dst");
  // Ожидание ответа стоит в колонке состояния тем же чипом с кружком и
  // подсказкой вопроса, что и у строки доски: слово «ждёт ответа» без него
  // теряло бы и вопрос, и живой признак.
  const wait = waitChip(d);
  if (wait) state.append(wait);
  else state.append(el("span", "st", draftRowState(d, works)));
  row.append(state);
  // Источника у самой записи нет: колонка заполнена у строк согласования, а
  // здесь стоит прочерк ячейки, чтобы геометрия обеих секций совпадала.
  row.append(el("td", "dsrc", ""));
  row.addEventListener("click", (ev) => {
    if (pick.contains(ev.target)) return;
    goKeepingChat(project + "/draft/" + d.id);
  });
  return row;
}

// Накопитель рисуется после ответа сервера, а не до него: очищенный заранее
// экран моргал бы пустотой на каждом обновлении по фокусу окна, а список уезжал
// бы к началу из-под пальца.
async function renderDrafts(project, works) {
  const screen = screenKey(route());
  const groups = document.getElementById("groups");
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/drafts");
  if (screenKey(route()) !== screen) return;
  // Число записей тут точнее счёта сервера: накопитель только что прочитан
  // своей ручкой.
  countsSet({ sess: (works || []).length,
    drafts: ((r.ok && r.body.drafts) || []).length });
  // Строки черновиков с подготовленным разбором заполняются общим ответом.
  const preparedRows = [];
  const items = [{
    key: "board-kind",
    sign: [project, "drafts", shownCounts.tasks, (works || []).length,
      shownCounts.drafts].join("|"),
    // Дорога назад к задачам это тот же таб, что и привёл сюда: хлебной
    // крошки над накопителем больше нет, она вела туда же вторым способом.
    make: () => boardKindBar(project, "drafts"),
  }, {
    key: "drafts-run",
    // Полоса запуска перерисовывается сама, изнутри: от выбора её подпись не
    // зависит нарочно, иначе отметка перебирала бы весь список на каждое
    // нажатие. А вот живые работы в подпись входят: по ним полоса решает, у
    // какой записи разбор уже идёт, и собранная однажды она отвечала бы по
    // позапрошлому состоянию машины.
    sign: [project, (works || []).filter((w) => w.live === WORK_BUSY || w.live === WORK_WAIT)
      .map((w) => w.id).join(",")].join("|"),
    make: () => draftRunBar(project, works, preparedRows),
    fill: (bar) => { draftRunBarFill(bar, project, works, preparedRows); },
  }];
  if (!r.ok) {
    const text = r.body.error || "накопитель не прочитался";
    items.push({
      key: "drafts-card",
      sign: "error|" + text,
      make: () => {
        const card = el("div", "card");
        card.append(el("div", "error", text));
        return card;
      },
    });
    sync(groups, items);
    return;
  }
  const drafts = r.body.drafts || [];
  const projectBase = "/api/projects/" + encodeURIComponent(project);
  // Состав согласования читается одним общим ответом на весь накопитель, а не
  // запросом по каждой записи (DK-1623): при сотнях черновиков волна запросов
  // по ID клала канал и посредника, и восстановление связи поднимало её заново.
  const preparedAll = await api(projectBase + "/drafts/prepared");
  if (!preparedAll.ok) {
    items.push({ key: "draft-prepared-error", sign: "error", make: () => el("div", "error", "Не удалось загрузить всё подготовленное") });
  }
  // Тип записи словом для колонки типа: словарь типов принадлежит проекту, и
  // называть тип его же словом честнее собственной таблицы имён.
  const typesView = await api(projectBase + "/drafts/types");
  const historyResult = await api(projectBase + "/drafts?history=1");
  if (screenKey(route()) !== screen) return;
  const typeTitles = {};
  for (const t of (typesView.ok && typesView.body.types) || []) typeTitles[t.name] = t.title;
  for (const v of (preparedAll.ok && preparedAll.body && preparedAll.body.views) || []) {
    if (!v || !v.state || v.state.state === "history") continue;
    if ((v.state.proposals || []).some((p) => !p.status)) {
      preparedRows.push({ view: v, draft: drafts.find((d) => d.id === v.id) || { id: v.id } });
    }
  }
  preparedRows.sort((a, b) => draftNum(a.draft) - draftNum(b.draft));
  const preparedIDs = new Set(preparedRows.map((e) => e.view.id));
  const grooming = drafts.filter((d) => !preparedIDs.has(d.id));
  // Выбор живёт этим экраном и этим списком: записи, которой больше нет в
  // накопителе (её разобрали), в выборе тоже быть не должно.
  const here = new Set(drafts.map((d) => d.id));
  for (const id of [...draftPick]) {
    if (!here.has(id)) draftPick.delete(id);
  }
  // Память отрисовок чистится по списку, а не целиком: строка, пережившая
  // обновление, свою отрисовку не перезаводит (её узел тот же), и снос всей
  // памяти оставил бы такие строки без кисти.
  for (const id of [...draftPickSays.keys()]) {
    if (!here.has(id)) draftPickSays.delete(id);
  }
  // Карточка списка держится в переменной: переключение порядка перебирает её
  // строки на месте, не ходя за ними на сервер. Данных для порядка в ответе
  // хватает, и второй запрос ради перестановки был бы лишним.
  let cardNode = null;
  const rowsFor = () => {
    const out = [];
    // Пустой накопитель говорит словами сервера: пустая таблица неотличима от
    // неотрисованной.
    if (!drafts.length) {
      const note = r.body.note || "черновиков нет";
      out.push({
        key: "empty",
        sign: note,
        make: () => {
          const band = tblBand("drafts", "bempty");
          band.cell.append(el("div", "empty", note));
          return band.tr;
        },
      });
    }
    // Ключ строки это ID черновика: обновление по фокусу окна трогает только те
    // строки, что изменились, и список не уезжает из-под пальца.
    for (const d of draftsSorted(grooming)) {
      // Отметка выбора входит в подпись строки: сама по себе она рисуется своим
      // же нажатием, а вот снятие выбора после запуска приходит со стороны, и без
      // подписи строка осталась бы отмеченной при пустом выборе. Состояние тоже:
      // «в разборе» и «ждёт ответа» приходят со стороны, живыми работами и
      // признаком ожидания.
      out.push({ key: d.id,
        sign: JSON.stringify(d) + (freshRow === d.id ? "|fresh" : "") +
          (draftPick.has(d.id) ? "|pick" : "") +
          "|" + draftRowState(d, works),
        make: () => draftRow(project, d, typeTitles, works) });
    }
    return out;
  };
  // Полоса заголовка секции общей таблицы: та же подача, что у ярусов доски,
  // потому что секции согласования и разбора стоят в одной таблице с одними
  // колонками (DK-1564, утверждённый макет).
  const secBand = (title, count) => () => {
    const band = tblBand("drafts", "secband");
    const head = el("div", "shead", title);
    head.append(el("span", "n", String(count)));
    band.cell.append(head);
    return band.tr;
  };
  // Шапка колонок вместо слова «Черновики» с числом: и слово, и число уже
  // стоят табом над списком, а место над колонками занимали зря. Порядок
  // правится нажатием на подпись, тем же приёмом, что у доски и сессий.
  const partsFor = () => {
    const parts = [{ key: "cols", sign: "cols", make: () => tblColgroup("drafts") }];
    if (drafts.length || preparedRows.length) {
      parts.push({
        key: "drafts-head",
        sign: tblHeadSign("drafts"),
        make: () => tblHead("drafts", () => { paintRows(); }),
      });
    }
    // Секция согласования стоит первой: подтвердить заведение важнее, чем
    // разбирать новое, и готовые задачи читаются раньше материала.
    if (preparedRows.length) {
      const rows = [{
        key: "pshead",
        sign: String(preparedRows.length),
        make: secBand("Согласовать заведение", preparedRows.length),
      }];
      for (const e of preparedRows) {
        const key = e.view.id;
        rows.push({
          key: "p-" + key,
          sign: JSON.stringify([e.view, e.draft]),
          make: () => preparedTableRow(project, e.view, e.draft, typeTitles),
        });
      }
      parts.push(tblBodyItem("drafts-prepared",
        rows.map((row) => row.key + "=" + row.sign).join("\n"), rows, "tsec"));
    }
    const rows = rowsFor();
    if (grooming.length && preparedRows.length) {
      rows.unshift({
        key: "dshead",
        sign: String(grooming.length),
        make: secBand("Разбор и оформление", grooming.length),
      });
    }
    parts.push(tblBodyItem("drafts-body",
      rows.map((row) => row.key + "=" + row.sign).join("\n"), rows));
    return parts;
  };
  const paintRows = () => { if (cardNode) sync(cardNode, partsFor()); };
  const parts = partsFor();
  items.push({
    key: "drafts-card",
    sign: parts.map((part) => part.key + "=" + part.sign).join("\n"),
    make: () => {
      const table = tblTable("drafts");
      cardNode = table;
      sync(table, partsFor());
      return table;
    },
    fill: (table) => {
      cardNode = table;
      sync(table, partsFor());
    },
  });
  if (drafts.length) {
    items.push({
      key: "drafts-foot",
      sign: "",
      make: () => {
        const foot = el("div", "nbar");
        foot.append(el("span", "hint", GROOM_HINT));
        const newDraft = el("button", "btn btn-sm", "Новый черновик");
        newDraft.addEventListener("click", (ev) => {
          ev.stopPropagation();
          goKeepingChat(project + "/new/draft");
        });
        foot.append(newDraft);
        return foot;
      },
    });
  }
  if (historyResult.ok && (historyResult.body.drafts || []).length) {
    const historyDrafts = historyResult.body.drafts;
    items.push({ key: "draft-history", sign: JSON.stringify(historyDrafts), make: () => {
      const section = el("section", "card");
      section.append(el("h2", "", "История разбора"));
      for (const draft of historyDrafts) {
        const button = el("button", "btn", draft.id + ": " + (draft.title || ""));
        button.type = "button";
        button.addEventListener("click", () => goKeepingChat(project + "/draft/" + draft.id));
        section.append(button);
      }
      return section;
    } });
  } else if (!historyResult.ok) {
    items.push({ key: "draft-history-error", sign: "error", make: () => el("div", "error", "История разбора не загрузилась") });
  }
  sync(groups, items);
}

// Поиск задач (LLD DK-328, решение 2). Поле стоит в шапке доски и на самом
// экране выдачи, а выдача занимает свой экран по адресу
// "#проект/find/<запрос>": выпадающий список под полем на телефоне дрался бы с
// клавиатурой за нижнюю половину экрана. Ищет сервер одной ручкой, а клиент не
// подменяет её чтением всей доски: архив с сотнями строк на телефон не тянут.

// Задержка ввода: пока человек печатает, каждая буква не уходит своим
// запросом. Четверть секунды это промежуток между словами, а не между
// буквами.
const FIND_WAIT = 250;

// Слова пустых случаев приезжают с сервера (состав источников знает он), а
// эти остаются на крайние случаи: ответ без слов и оборванная связь.
const FIND_EMPTY = "По запросу ничего нет.";

let findTimer = null;

// Поколение запроса: ответ на прежний запрос приходит после того, как человек
// дописал слово, и нарисованный поверх свежей выдачи он показывал бы чужие
// строки. Отменяется тут именно отрисовка: сам ответ сервера уже в пути.
let findGen = 0;

function findInput(cls, q) {
  const box = el("div", cls);
  const ico = el("span", "fico");
  ico.append(icon("i-find"));
  box.append(ico);
  const input = el("input", "");
  input.type = "text";
  input.value = q || "";
  input.placeholder = "Поиск задач";
  input.setAttribute("autocomplete", "off");
  input.setAttribute("aria-label", "Поиск по доске, черновикам и архиву");
  const clear = el("button", "fclear");
  clear.setAttribute("aria-label", "Сбросить поиск");
  clear.append(icon("close"));
  wireFindField(input, clear, true);
  // Крестик стоит после поля: fill экрана выдачи ищет поле вторым узлом.
  box.append(input, clear);
  return box;
}

// Поле поиска: набор с задержкой, ввод отправляет запрос сразу. Поля два, в
// шапке и на экране выдачи, и содержимым поля с экрана выдачи не уводят:
// набор там держит клавиатуру, ушедшую вместе с телефонным экраном при любой
// паузе между буквами (DK-1041). У поля шапки короткий и пустой запрос
// по-прежнему возвращают доску (DK-397), оно живёт вне списка и переход
// переживает. Третий аргумент отличает поле экрана выдачи.
function wireFindField(input, clear, screen) {
  const showClear = () => { if (clear) clear.hidden = !input.value; };
  const reset = () => {
    clearTimeout(findTimer);
    input.value = "";
    showClear();
    findGo("", screen);
  };
  input.addEventListener("input", () => {
    showClear();
    findType(input.value, screen);
  });
  input.addEventListener("keydown", (ev) => {
    // Escape это отказ от поиска у поля шапки: поле пустеет, и экран
    // возвращается к тому, что было под выдачей. У поля экрана выдачи
    // findGo с тем же screen никуда не уводит, запрос просто стирается.
    if (ev.key === "Escape") {
      reset();
      return;
    }
    if (ev.key !== "Enter") return;
    clearTimeout(findTimer);
    findGo(input.value, screen);
  });
  if (clear) {
    clear.addEventListener("click", () => {
      reset();
      if (input.focus) input.focus();
    });
    showClear();
  }
}

// Набор с задержкой: запрос уезжает в адрес, а не в ручку напрямую, и экран
// выдачи собирается тем же путём, каким открывается по ссылке.
function findType(value, screen) {
  clearTimeout(findTimer);
  findTimer = setTimeout(() => { findGo(value, screen); }, FIND_WAIT);
}

// Столько знаков сервер ждёт от запроса (searchMinQuery в search.go): короче
// он не ищет, и экран выдачи до этого порога не открывается вовсе.
const FIND_MIN = 2;

// Второй аргумент true у поля экрана выдачи: набор и стирание там держат
// экран при любой длине запроса, а короткое и пустое поле отвечает
// подсказкой сервера про два символа, а не уходом на доску (DK-1041). Уход с
// выдачи на телефоне остаётся за крошкой «Доска» и кнопкой «назад».
function findGo(value, screen) {
  const rt = route();
  // В табе сессий поле фильтрует его собственные строки: доска тут ни при чём,
  // и уводить отсюда в выдачу по задачам значит отвечать не на тот вопрос
  // (замечание пользователя).
  if (rt.sess) {
    const q = String(value).trim();
    const base = rt.proj + "/sess" + (q ? "/" + encodeURIComponent(q) : "");
    // Пустой запрос это весь раздел, и адрес у него прежний: экран тут не
    // меняется, меняется только отбор строк.
    const hash = "#" + (rt.chat ? base + "/chat/" + rt.chat : base);
    if (hash !== "#" + location.hash.replace(/^#/, "")) location.replace(hash);
    return;
  }
  const project = shownProject || route().proj;
  if (!project) return;
  const q = String(value).trim();
  // Пустое поле шапки это отказ от поиска, а не поиск пустоты: экран выдачи
  // уходит целиком и открывается доска. Прежде адрес оставался «.../find/»,
  // выдача висела прежними строками, а следом за ней вставала пустая с
  // надписью про два символа, и лечилось это только перезагрузкой (замечание
  // пользователя). Короче двух знаков это ещё не запрос: сервер такой не
  // ищет и отвечает словами про два символа. У поля экрана выдачи это не
  // отказ, а ожидание нового запроса: содержимое поля не должно решать за
  // человека, что он закончил искать (развилка «правило» DK-1041), и ветка
  // ниже для него не выполняется.
  if (!screen && Array.from(q).length < FIND_MIN) {
    if (!route().find) return;
    goKeepingChat(project);
    return;
  }
  const base = project + "/find/" + encodeURIComponent(q);
  // Открытый разговор переезжает и с каждой набранной буквой. Замена адреса
  // хвост панели не дописывала, и поиск оставался единственной дорогой, что
  // закрывает чат: первая же буква сносила его с экрана.
  const chat = route().chat;
  const hash = "#" + (chat ? base + "/chat/" + chat : base);
  if (hash === "#" + location.hash.replace(/^#/, "")) return;
  // Набор это не переход: каждая буква отдельной записью в истории браузера
  // превратила бы «назад» в перемотку по буквам. Переход на экран выдачи
  // записью остаётся, с него «назад» и возвращает на доску.
  if (route().find) location.replace(hash);
  else goKeepingChat("#" + base);
}

// Курсор в поле поиска по косой черте: руки на клавиатуре, и тянуться мышью к
// шапке ради поиска не надо. В поле ввода косая черта остаётся косой чертой.
function wireFindKey() {
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "/" || ev.metaKey || ev.ctrlKey || ev.altKey) return;
    const at = document.activeElement;
    const tag = at && at.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || (at && at.isContentEditable)) return;
    if (ev.preventDefault) ev.preventDefault();
    const field = document.getElementById("hq");
    if (field && field.focus) field.focus();
  });
}

// Подсветка совпадений: текст режется на куски вокруг запроса, найденное
// уходит в <mark>. Регистр не важен, как и на сервере. Куски вставляются
// текстовыми узлами, HTML из данных по-прежнему не собирается.
function markHits(box, text, q) {
  const src = String(text === undefined || text === null ? "" : text);
  const needle = String(q || "").trim().toLowerCase();
  if (!needle) {
    box.append(document.createTextNode(src));
    return box;
  }
  const low = src.toLowerCase();
  let at = 0;
  for (;;) {
    const hit = low.indexOf(needle, at);
    if (hit < 0) break;
    if (hit > at) box.append(document.createTextNode(src.slice(at, hit)));
    box.append(el("mark", "hit", src.slice(hit, hit + needle.length)));
    at = hit + needle.length;
  }
  if (at < src.length) box.append(document.createTextNode(src.slice(at)));
  return box;
}

// Строка выдачи. Группы рисуются одним путём, а разница между ними это то, что
// у строки заполнено: у доски секция с ценой и рангом, у черновика возраст, у
// архивной строки дата закрытия (ранга и цены в архиве нет вовсе), у найденной
// в тексте цитата с местом файла.
function findRow(project, key, row, q) {
  // Строка выдачи нажимается, и курсор об этом говорит: со стрелкой она
  // читалась как подпись, а не как дорога (замечание 3 четырнадцатого круга
  // POC). Класс тот же, каким помечены нажимаемые строки накопителя.
  const tr = el("div", "srow clicky");
  tr.append(el("span", "id", row.id));
  const st = withFull(el("span", "st fst"), row.title || "");
  markHits(st, row.title || "", q);
  if (row.quote) {
    const quote = el("div", "fquote");
    markHits(quote, row.quote, q);
    st.append(quote);
  }
  tr.append(st);
  const meta = el("span", "sm");
  if (row.section) meta.append(el("span", "chip", row.section));
  if (row.closed) meta.append(el("span", "chip", "закрыта " + row.closed));
  if (row.where) meta.append(el("span", "chip", row.where));
  if (row.type && row.type !== "task") meta.append(el("span", "chip", row.type));
  if (row.cost && row.cost !== "-") meta.append(el("span", "chip", row.cost));
  if (row.age_words) meta.append(el("span", "stale", row.age_words));
  if (row.file) {
    meta.append(el("span", "stale", row.file + (row.line ? ":" + row.line : "")));
  }
  if (row.r) meta.append(rankCell(row));
  tr.append(meta);
  // Черновик ведёт на свой экран, найденный LLD на форму документа, остальное
  // на экран задачи: закрытая задача открывается там же, файлом и без правок.
  tr.addEventListener("click", () => {
    goKeepingChat(key === "drafts" ? project + "/draft/" + row.id
      : row.file && row.file.startsWith("docs/lld/") ? project + "/doc/" + row.file.slice("docs/".length)
      : project + "/" + row.id);
  });
  return tr;
}

function findGroupItems(project, group, q) {
  const rows = (group.rows || []).map((row) => ({
    key: group.key + "-" + row.id,
    sign: JSON.stringify(row) + "|" + q,
    make: () => findRow(project, group.key, row, q),
  }));
  if (group.note) {
    rows.push({ key: group.key + "-note", sign: group.note, make: () => el("div", "error", group.note) });
  }
  // Урезанная выдача не выглядит полной: хвост назван числом и тем, что с ним
  // делать.
  if (group.more) {
    const tail = "ещё " + group.more + " " +
      plural(group.more, "совпадение", "совпадения", "совпадений") + ", уточните запрос";
    rows.push({ key: group.key + "-more", sign: tail, make: () => el("div", "empty", tail) });
  }
  const total = (group.rows || []).length + (group.more || 0);
  return [{
    key: "find-head-" + group.key,
    sign: group.title + "|" + total,
    make: () => {
      const head = el("div", "chd");
      head.append(el("b", "", group.title));
      head.append(el("span", "cnt", String(total)));
      return head;
    },
  }, {
    key: "find-card-" + group.key,
    sign: rows.map((r) => r.key + "=" + r.sign).join("\n"),
    make: () => {
      const card = el("div", "card");
      sync(card, rows);
      return card;
    },
    fill: (card) => { sync(card, rows); },
  }];
}

// Форма LLD (круг 2 POC DK-470): документ docs/lld собранной разметкой, той
// же формой, что задача и черновик, без лишних рамок и полей. По умолчанию
// чтение, правку включает карандаш, сохранение уводит текст ручкой PUT /doc
// и коммитом; режим чтения разворачивает текст на всю страницу.
const docDraft = { path: "", text: "", dirty: false, edit: false };
async function renderDoc(project, path) {
  const groups = document.getElementById("groups");
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/doc?path=" + encodeURIComponent(path));
  if (!r.ok) {
    sync(groups, [{
      key: "doc-err",
      sign: path + "|" + r.status,
      make: () => el("div", "error", r.body.error || ("документ не прочитался (" + r.status + ")")),
    }]);
    return;
  }
  if (docDraft.path !== path) {
    docDraft.path = path;
    docDraft.text = "";
    docDraft.dirty = false;
    docDraft.edit = false;
  }
  const said = r.body.text || "";
  const form = { text: docDraft.dirty ? docDraft.text : said };
  const name = (path.split("/").pop() || "").replace(/\.md$/, "");
  const taskId = (name.match(/^[A-Za-z]+-[0-9]+/) || [""])[0];
  // Заголовок берётся из первой решётки документа; ID из него уходит в номер
  // рядом и второй раз в заголовке не повторяется.
  let titleText = (said.split("\n").find((ln) => ln.startsWith("# ")) || "").replace(/^#\s*/, "") || name;
  if (taskId && titleText.startsWith(taskId + ":")) {
    titleText = titleText.slice(taskId.length + 1).trim();
  }
  const crumb = [
    { text: "Доска " + project, go: () => { goKeepingChat(project); } },
    { text: "LLD", go: () => { goKeepingChat(project + "/lld"); } },
  ];
  if (taskId) {
    crumb.push({ text: taskId, go: () => { goKeepingChat(project + "/" + taskId); } });
  }
  // Путь документа последней крошкой: по нему файл открывают в редакторе, и
  // другого места, где его видно, на экране нет.
  crumb.push({ text: "docs/" + path });
  sync(groups, [{
    key: "doc-page",
    sign: [project, path, said.length, docDraft.dirty, docDraft.edit].join("|"),
    make: () => formPage({
      key: "doc", project, id: taskId || name,
      crumb,
      num: taskId,
      titleText,
      detail: { file: "docs/" + path, text: said, note: "документ пуст" },
      form,
      has: { file: true, pencil: true, read: true },
      penLabel: "Править документ",
      edit: docDraft.edit,
      onEdit: (on) => {
        docDraft.path = path;
        docDraft.edit = on;
      },
      check: () => {
        const dirty = form.text !== said;
        docDraft.path = path;
        docDraft.dirty = dirty;
        docDraft.text = form.text;
        return { dirty, refusal: form.text.trim() ? "" : "пустой текст затёр бы документ" };
      },
      onSave: () => { saveDoc(project, path, form.text).catch(console.error); },
      onDrop: () => {
        docDraft.dirty = false;
        docDraft.edit = false;
        const shown = findKey(groups, "doc-page");
        if (shown) shown.dataset.psign = "";
        renderDoc(project, path).catch(console.error);
      },
    }).page,
  }]);
}

async function saveDoc(project, path, text) {
  sayResult("сохранение docs/" + path + "...");
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/doc?path=" + encodeURIComponent(path), { method: "PUT", body: { text } });
  sayResult(apiSaid(r), !r.ok);
  if (!r.ok) return;
  docDraft.dirty = false;
  docDraft.edit = false;
  const shown = findKey(document.getElementById("groups"), "doc-page");
  if (shown) shown.dataset.psign = "";
  await renderDoc(project, path);
}

// Раздел LLD (круг 2 POC DK-470): дизайны проекта одним списком, свежие
// сверху. Строка показывает задачу, заголовок документа и дату правки;
// поиск идёт по имени, заголовку и тексту, совпадение по тексту едет
// цитатой, как в поиске задач. Запрос живёт в адресе, как у выдачи поиска.
let lldGen = 0;
let lldTimer = 0;
function lldType(project, value) {
  clearTimeout(lldTimer);
  lldTimer = setTimeout(() => {
    const base = project + "/lld/" + encodeURIComponent(String(value).trim());
    const chat = route().chat;
    const hash = "#" + (chat ? base + "/chat/" + chat : base);
    if (hash === "#" + location.hash.replace(/^#/, "")) return;
    if (route().lldList) location.replace(hash);
    else goKeepingChat("#" + base);
  }, FIND_WAIT);
}

async function renderLld(project, q) {
  const groups = document.getElementById("groups");
  // Полоса табов доски стоит вместо крошки «Доска проект»: список LLD это
  // четвёртый таб, и дорогу на доску ему показывает сама полоса. Крошка со
  // ссылкой на список остаётся у открытого документа.
  const head = [{
    key: "lld-bar",
    sign: project,
    make: () => boardKindBar(project, "lld"),
  }, {
    key: "lld-q",
    sign: project,
    make: () => {
      const box = el("div", "fqbar");
      const ico = el("span", "fico");
      ico.append(icon("i-find"));
      box.append(ico);
      const input = el("input", "");
      input.type = "text";
      input.value = q || "";
      input.placeholder = "Поиск LLD";
      input.setAttribute("autocomplete", "off");
      input.setAttribute("aria-label", "Поиск LLD по названию и тексту");
      input.addEventListener("input", () => { lldType(project, input.value); });
      box.append(input);
      return box;
    },
    fill: (box) => {
      const input = box.children[1];
      if (document.activeElement !== input && input.value !== q) input.value = q;
    },
  }];
  const fresh = !findKey(groups, "lld-q");
  if (fresh) sync(groups, head);
  const gen = ++lldGen;
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/lld" + (q ? "?q=" + encodeURIComponent(q) : ""));
  if (gen !== lldGen) return;
  if (!r.ok) {
    sync(groups, [...head, {
      key: "lld-err",
      sign: String(r.status),
      make: () => el("div", "error", r.body.error || ("список LLD не прочитался (" + r.status + ")")),
    }]);
    return;
  }
  const rows = r.body.rows || [];
  const items = rows.map((row) => ({
    key: "lld-" + row.file,
    sign: JSON.stringify(row) + "|" + q,
    make: () => {
      const tr = el("div", "srow clicky");
      tr.append(el("span", "id", row.id || ""));
      const st = withFull(el("span", "st fst"), row.title || row.file);
      markHits(st, row.title || row.file, q);
      if (row.quote) {
        const quote = el("div", "fquote");
        markHits(quote, row.quote, q);
        st.append(quote);
      }
      tr.append(st);
      const meta = el("span", "sm");
      meta.append(el("span", "stale", "docs/" + row.file + (row.line ? ":" + row.line : "")));
      if (row.date) meta.append(el("span", "chip", row.date));
      tr.append(meta);
      tr.addEventListener("click", () => { goKeepingChat(project + "/doc/" + row.file); });
      return tr;
    },
  }));
  if (!items.length) {
    items.push({
      key: "lld-empty",
      sign: q || "",
      make: () => el("div", "empty", q ? "ничего не нашлось, уточните запрос" : "в docs/lld пусто"),
    });
  }
  sync(groups, [...head, ...items]);
}

async function renderFind(project, q) {
  const groups = document.getElementById("groups");
  const head = [{
    key: "find-crumb",
    sign: project,
    make: () => {
      const crumb = el("div", "crumb");
      const back = el("span", "crumb-back", "Доска " + project);
      back.addEventListener("click", () => { goKeepingChat(project); });
      crumb.append(back);
      return crumb;
    },
  }, {
    key: "find-q",
    sign: project + "|" + q,
    make: () => findInput("fqbar", q),
    // Поле переживает перерисовку: пересобранное на каждой букве, оно теряло
    // бы курсор вместе с набранным. Значение правится только вне фокуса, иначе
    // набор дёргался бы под пальцами.
    fill: (box) => {
      const input = box.children[1];
      if (document.activeElement !== input && input.value !== q) input.value = q;
    },
  }];
  // Поле шапки синхронизирует с адресом сам paint: тут оно не трогается.
  // Первый заход рисует крошку с полем сразу, до ответа сервера: пустой экран
  // не давал бы набрать запрос. Дальше прежняя выдача стоит, пока не приехала
  // новая, и экран не моргает пустотой на каждой букве.
  const fresh = !findKey(groups, "find-q");
  if (fresh) {
    sync(groups, head);
    // Пустой запрос это заход с лупы: поле открылось ради набора, и экрану не
    // нужно второго касания ради курсора. Курсор ставится после вставки узла в
    // документ, а не при сборке: фокус на неприкреплённом узле пуст, и
    // приёмка находила ровно это (хвост DK-325).
    if (!q) {
      const box = findKey(groups, "find-q");
      if (box) box.children[1].focus();
    }
  }
  const gen = ++findGen;
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/search?q=" + encodeURIComponent(q));
  if (gen !== findGen) return;
  const items = head.slice();
  if (!r.ok) {
    const text = r.body.error || "поиск не отработал (" + r.status + ")";
    items.push({
      key: "find-error",
      sign: text,
      make: () => {
        const card = el("div", "card");
        card.append(el("div", "error", text));
        return card;
      },
    });
    sync(groups, items);
    return;
  }
  for (const group of r.body.groups || []) {
    if (!(group.rows || []).length && !group.note) continue;
    for (const item of findGroupItems(project, group, q)) items.push(item);
  }
  // Пустая выдача говорит словами сервера, где искали: молчаливая пустота
  // неотличима от «архив в поиск не входит».
  if (items.length === head.length) {
    const note = r.body.note || FIND_EMPTY;
    items.push({ key: "find-empty", sign: note, make: () => el("div", "empty", note) });
  }
  sync(groups, items);
}

// Удаление записи накопителя: причина уезжает сообщением коммита доски, и без
// неё ручка запись не трогает.
async function dropDraft(project, id, reason) {
  sayResult("удаление черновика " + id + "...");
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/drafts/" + encodeURIComponent(id), { method: "DELETE", body: { reason } });
  sayResult(apiSaid(r), !r.ok);
  return r.ok;
}






// Запись переписал кто-то ещё, пока человек правил её тут: текст с диска
// показывается рядом с формой целиком, а набранное остаётся в поле. Свести их
// за человека нечем, второго писателя тут двое, разбор и вторая вкладка, и что
// оставить, знает только он.
function showDraftClash(said) {
  const page = findKey(document.getElementById("groups"), "draft-page");
  if (!page) return;
  const was = page.querySelector(".dclash");
  if (was) was.remove();
  const card = el("div", "card dclash");
  const head = el("div", "chd");
  head.append(el("b", "", "Запись на диске изменилась"));
  head.append(el("span", "stale", "набранное осталось в поле, ниже текст с диска"));
  card.append(head, el("pre", "dclash-text", said));
  page.append(card);
}

// Сохранение записи накопителя: текст правится тем же полем, что и постановка
// задачи, и уезжает целиком одной ручкой. Пустой текст отбивается до похода на
// сервер: он затёр бы запись, а удаление у черновика своё, с причиной. База это
// хэш текста, с которым экран открывался: писателей у записи двое, человек и
// разбор, и без базы сохранение молча затирало бы чужую правку.
async function saveDraftText(project, id, text, base) {
  sayResult("сохранение черновика " + id + "...");
  const r = await api("/api/projects/" + encodeURIComponent(project) +
    "/drafts/" + encodeURIComponent(id), { method: "PUT", body: { text, base } });
  sayResult(apiSaid(r), !r.ok);
  if (!r.ok) {
    // Правка остаётся тронутой: перерисовка над тронутой формой не идёт, и
    // набранное лежит в поле, пока человек не решит его судьбу.
    if (r.status === 409 && r.body.text) showDraftClash(r.body.text);
    return false;
  }
  taskDraft.dirty = false;
  // Сохранение возвращает просмотр: правка кончилась, и держать поле открытым
  // незачем.
  taskDraft.edit = false;
  await refresh();
  return true;
}

// Карточек исхода груминга на форме записи нет ни одной: разговор с агентом
// всегда идёт в чате, там же видно и чем кончился разбор, а на доске исход
// виден по факту, строкой или её отсутствием (решение пользователя). Прежде
// форма пересказывала след разбора шестью состояниями, и человек читал их
// вместо самой записи.

// Груминг это его собственная сессия (draftSession, имя task-<ID>), а не
// всякий разговор про запись. Прежде идущим разбором считалась любая работа с
// тем же ID, и открытый чат о черновике показывал форме «груминг идёт», хотя
// tmux-сессии разбора не было вовсе (замечание пользователя по DK-502). Тот же
// признак разводит работу и разговор у строк доски (talk).
function draftGrooming(works, id) {
  return Boolean((works || []).find((w) => w.id === id && w.via === "tmux" && !w.talk && !w.consent));
}

// Опрос движения работы: пока по строке может пойти или кончиться ход, экран
// перечитывается по кругу, той же механикой, какой панель разговора дожидается
// доставки реплики. Зовут его два экрана: запись накопителя ждёт исхода
// разбора, а доска ждёт у своих строк и начала работы, и конца. Груминг идёт
// живым чатом, и его сессия переживает конец разбора: без опроса строка стояла
// бы под «Стопом» до перезагрузки страницы (замечание пользователя). Таймер один: следующий заводит очередная перерисовка, пока
// работа жива, а её конец круг обрывает сам, без своего таймера. Уход с экрана
// снимает опрос вместе с остальными живыми потоками (agentLive).
const DRAFT_GROOM_POLL = pollRate("groom", 3000);
let draftPoll = null;
let draftPollWired = false;
function watchRunning() {
  if (!draftPollWired) {
    draftPollWired = true;
    agentLive.push(() => {
      if (draftPoll !== null) draftPoll();
      draftPoll = null;
      draftPollWired = false;
    });
  }
  if (draftPoll !== null) return;
  // Круг строки идёт первым рядом: на доску человек смотрит сразу, и «Стоп»
  // ступенькой опоздал бы к первому же взгляду.
  draftPoll = pollOnce(DRAFT_GROOM_POLL, () => {
    draftPoll = null;
    refresh().catch(console.error);
  }, true);
}

const draftPreparedDirty = new Set();

// Экран согласования называет подготовленный исход add подготовленной задачей
// (DK-1545): до решения человека статус «На согласовании», после решения
// «подтверждена» или «отклонена». Удаление говорит в среднем роде,
// неизвестный исход тоже.
const draftOutcomeTitles = { add: "Задача", attach: "Приписка", defer: "Отсрочка", drop: "Удаление" };
// Тип строки доски и вид приёмки словами: коды «bug» и «mixed» человек на
// экране согласования читать отказался, а подписи уже есть в макете
// (DK-1564, замер QA 2026-11-06). LLD остаётся сам собой: это имя
// собственного рода задач, а не код.
const boardTypeTitles = { task: "Задача", bug: "Баг", LLD: "LLD" };
const acceptTitles = { agent: "Проверка агентом", mixed: "Проверка с вашим участием", user: "Проверка за вами" };
// Статус согласования одной подписью во всех местах: таблица, состав записи и
// шапка экрана задачи говорят нерешённой «На согласовании» чипом ожидания, а
// решения словами исхода (DK-1564, утверждённый макет).
function preparedStatusChip(task) {
  return el("span", "chip" + (task.status ? "" : " c-wait"), draftCardStatus(task.outcome, task.status));
}
function draftCardStatus(outcome, status) {
  const feminine = outcome === "add" || outcome === "attach" || outcome === "defer";
  if (status === "accepted") return feminine ? "Подтверждена" : "Подтверждено";
  if (status === "rejected") return feminine ? "Отклонена" : "Отклонено";
  return "На согласовании";
}

async function confirmDraftPrepared(projectBase, views) {
  const snapshots = [];
  const decisions = [];
  for (const view of views) {
    if (!view.ready) { sayResult(view.reason || "Разбор ещё не готов к подтверждению", true); return false; }
    const tasks = (view.state && view.state.proposals || []).filter((p) => !p.status);
    if (!tasks.length) continue;
    snapshots.push({ source: view.id, digest: view.basis, revision: view.state.pack_revision });
    for (const p of tasks) decisions.push({ source: view.id, proposal: p.id, revision: p.revision, action: "accept" });
  }
  if (!decisions.length) { sayResult("Нет подготовленных задач для подтверждения", true); return false; }
  const result = await api(projectBase + "/drafts/prepared/confirm", { method: "POST", body: { snapshots, decisions } });
  const ids = result.ok ? (result.body.results || []).flatMap((r) => r.ids || []).join(", ") : "";
  sayResult(apiSaid(result) + (ids ? ": " + ids : ""), !result.ok);
  return result.ok;
}

function draftIdeaBox(project, id, locked) {
  const { block: box, body } = formContentBlock("Мысль по записи", "draft-idea");
  const input = el("textarea");
  input.rows = 3;
  input.setAttribute("aria-label", "Мысль по записи");
  input.placeholder = "напишите мысль, не заходя в разбор";
  input.disabled = locked;
  const send = el("button", "btn", "Оставить мысль");
  send.type = "button";
  send.disabled = locked;
  const put = async () => {
    const thought = input.value.trim();
    if (!thought) { sayResult("Мысль пуста: напишите, что приписать в запись", true); return; }
    send.disabled = true;
    const result = await api("/api/projects/" + encodeURIComponent(project) + "/drafts/" + encodeURIComponent(id) + "/ideas",
      { method: "POST", body: { text: thought } });
    sayResult(apiSaid(result), !result.ok);
    if (result.ok) { input.value = ""; await refresh(); }
    send.disabled = locked;
  };
  send.addEventListener("click", () => { put().catch(console.error); });
  input.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) { ev.preventDefault(); put().catch(console.error); }
  });
  const footer = el("div", "draft-idea-footer");
  footer.append(send);
  body.append(input, footer);
  return box;
}

// preparedNumber называет подготовленную задачу её номером доски (DK-1564):
// номер закрепляется до применения решения, у новых задач совпадает с ключом, а
// у унаследованных живёт рядом с прежним ключом. Ссылки остаются по ключу, а
// читает человек номер.
function preparedNumber(task) {
  return String((task && task.board_id) || (task && task.id) || "");
}

// preparedTitle называет подготовленную задачу словами там, где своего
// заголовка у неё нет (DK-1564): смысл ищется в первой строке описания, потом
// в причине, и лишь затем в слове исхода. Заголовок не остаётся пустым нигде:
// таблица, состав и шапка называют задачу одним и тем же fallback.
function preparedTitle(task) {
  const own = String(task && task.title || "").trim();
  if (own) return own;
  const first = String(task && task.text || "").split("\n")
    .map((s) => s.trim()).find((s) => s.length > 0) || "";
  if (first) return first;
  const reason = String(task && task.reason || "").trim();
  if (reason) return reason;
  return draftOutcomeTitles[task && task.outcome] || "Задача";
}

// Ранг подготовки приезжает с доски формулой слагаемых, а читает человек
// итогом: «37» вместо «25+5+3+0+4» (DK-1564, замер QA 2026-11-06). Слагаемые
// остаются полю правки и подсказкам, чужая строка показывается как есть.
function rankSum(rank) {
  const raw = String(rank || "").trim();
  if (!raw) return "";
  const parts = raw.split("+").map((s) => s.trim());
  if (!parts.every((s) => /^\d+$/.test(s))) return raw;
  return String(parts.reduce((was, s) => was + Number(s), 0));
}

// Тип подготовленной задачи словами: у заведения слово несёт тип строки
// доски, у прочих исходов сам исход и есть тип («Удаление», «Приписка»), и
// подменять его типом по умолчанию нельзя (DK-1564, замер QA 2026-11-06).
function preparedType(task) {
  if (task.outcome && task.outcome !== "add") return draftOutcomeTitles[task.outcome] || "Задача";
  return boardTypeTitles[task.board_type] || task.board_type || "Задача";
}

// leadIdTrim срезает ведущий номер самой записи с её заголовка: номер стоит
// рядом крупно и в ссылке источника, и повтор «XR-005: XR-005: ...» читается
// эхом. Удаляется только ведущий ID самой записи, упоминания других задач в
// тексте остаются (DK-1564).
function leadIdTrim(text, id) {
  if (!id) return text;
  return String(text || "").replace(
    new RegExp("^" + id.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ":\\s*"), "");
}

// preparedSrow это строка подготовленной задачи в составе записи: номер,
// название, ранг и состояние, тем же срезом строки, каким состав цели носит
// свои задачи (DK-1564, утверждённый макет). Решённые задачи открываются той
// же строкой: старые ссылки из чатов ведут именно на них.
function preparedSrow(project, draftId, task) {
  const row = el("div", "srow clicky");
  row.append(el("span", "id", preparedNumber(task)));
  const title = preparedTitle(task);
  row.append(withFull(el("span", "st", title), title));
  const meta = el("span", "sm");
  if (task.rank) {
    const sum = rankSum(task.rank);
    const rank = el("span", "rank", sum);
    if (sum !== String(task.rank).trim()) withTip(rank, "слагаемые: " + task.rank);
    meta.append(rank);
  }
  meta.append(preparedStatusChip(task));
  const receipt = task.result || {};
  for (const got of (Array.isArray(receipt.ids) ? receipt.ids : [])) {
    const link = el("button", "linkish", got);
    link.type = "button";
    link.addEventListener("click", (ev) => {
      ev.stopPropagation();
      goKeepingChat(project + (receipt.outcome === "defer" ? "/draft/" : "/") + got);
    });
    meta.append(link);
  }
  row.append(meta);
  row.addEventListener("click", () => { goKeepingChat(project + "/draft/" + draftId + "/prepared/" + task.id); });
  return row;
}

function draftConclusion(project, view) {
  const text = String(view && view.conclusion || "");
  const { block, body } = formContentBlock("Заключение разбора", "draft-conclusion");
  const rendered = mdRender(text, project);
  const heading = rendered.firstElementChild;
  if (heading && heading.classList.contains("mdh") && heading.textContent.trim() === "Заключение разбора") heading.remove();
  body.append(rendered);
  return block;
}

function draftPreparedComp(project, view) {
  const { block: card, body } = formContentBlock("Задачи разбора", "draft-tasks comp");
  const state = view && view.state || {};
  const tasks = (Array.isArray(state.proposals) ? state.proposals : []).filter((p) => p.outcome === "add");
  const live = tasks.filter((t) => !t.status);
  const done = tasks.filter((t) => t.status);
  const id = view && view.id || "";
  if (!tasks.length) {
    const message = state.analysis === "error" ? "Не удалось разобрать запись. Можно повторить разбор." :
      state.analysis === "empty" ? "Разбор ничего не подготовил. Обсудите с агентом, что нужно уточнить." : "Подготовленных задач нет";
    body.append(el("div", "empty", message));
    return card;
  }
  for (const task of live) body.append(preparedSrow(project, id, task));
  if (done.length) {
    const fold = el("div", "more", "Ещё " + done.length + " " +
      plural(done.length, "решённая задача", "решённые задачи", "решённых задач"));
    const box = el("div", "");
    box.hidden = true;
    for (const task of done) box.append(preparedSrow(project, id, task));
    fold.addEventListener("click", () => {
      box.hidden = !box.hidden;
      fold.textContent = box.hidden
        ? "Ещё " + done.length + " " + plural(done.length, "решённая задача", "решённые задачи", "решённых задач")
        : "Свернуть решённые";
    });
    body.append(fold, box);
  }
  return card;
}

function preparedTableRow(project, view, draft, typeTitles) {
  const row = el("tr", "dsrow clicky");
  row.append(tblCell("dimp").cell, el("td", "id", view.id));
  const { cell: titlec, box: titleb } = tblCell("dtt");
  const title = draft.title || view.id;
  titleb.append(withFull(el("span", "st", title), title));
  row.append(titlec, el("td", "dtype", typeTitles[draft.type] || draft.type || ""));
  row.append(el("td", "drank", DRAFT_PRIO[draft.prio] || ""), el("td", "dsize", ""));
  const { cell: statec, box: stateb } = tblCell("dst");
  const state = el("span", "chip", view.ready ? "На согласовании" : "Нужна доработка");
  if (view.reason) withTip(state, view.reason);
  stateb.append(state);
  row.append(statec);
  const { cell: srcc, box: srcb } = tblCell("dsrc");
  const count = (view.state.proposals || []).filter((p) => p.outcome === "add" && !p.status).length;
  srcb.append(el("span", "", count ? count + " " + plural(count, "задача", "задачи", "задач") : "Заключение разбора"));
  row.append(srcc);
  row.addEventListener("click", () => { goKeepingChat(project + "/draft/" + view.id); });
  return row;
}

const BARRIER_VALUES = ["", "глаза", "доступ", "необратимость", "секрет", "согласие", "событие"];
const preparedDraft = { key: "", edit: false };

async function savePreparedTask(project, id, view, edited) {
  const result = await api("/api/projects/" + encodeURIComponent(project) + "/drafts/" + encodeURIComponent(id) + "/prepared",
    { method: "PUT", body: { base: view.snapshot, proposal: edited } });
  sayResult(apiSaid(result), !result.ok);
  if (result.ok) {
    draftPreparedDirty.delete(id);
    preparedDraft.edit = false;
    // Временный ключ новой задачи живёт только в этом ответе: сохранение
    // выдаёт задаче постоянный номер доски и возвращает его в assigned, и
    // экран переезжает на номер, иначе подтверждению не на что встать
    // (DK-1564, решение 6). Правка прежней задачи приходит без assigned и
    // остаётся на своём ключе.
    const assigned = (result.body && result.body.assigned) || {};
    goKeepingChat(project + "/draft/" + id + "/prepared/" + (assigned[edited.id] || edited.id));
    await refresh();
  }
}

// renderDraftPrepared это экран подготовленной задачи (DK-1564, решение 4):
// сюда ведёт строка-ссылка из реплики согласования. Открывается чтением по
// стандарту форм DK-1438, правка включается карандашом.
async function renderDraftPrepared(project, id, key) {
  if (key === "new") return goDraftInstead(project, id);
  const groups = document.getElementById("groups");
  const base = "/api/projects/" + encodeURIComponent(project) + "/drafts/" + encodeURIComponent(id);
  // Запись читается вместе с подготовленным: её первая строка это короткое
  // название источника в ссылке сверху экрана задачи (DK-1564, утверждённый
  // макет), и ждать её отдельным походом незачем.
  const [result, record] = await Promise.all([api(base + "/prepared"), api(base)]);
  if (!result.ok) {
    sync(groups, [{ key: "draft-prepared-page", sign: "miss " + id + " " + key + " " + (result.body && result.body.error || ""),
      make: () => formPage({
        key: "draft-prepared", project, id, num: id,
        crumb: [
          { text: "Доска " + project, go: () => { goKeepingChat(project); } },
          { text: "Черновики", go: () => { goKeepingChat(project + "/drafts"); } },
          { text: id, go: () => { goKeepingChat(project + "/draft/" + id); } },
        ],
        titleText: id, detail: { note: (result.body && result.body.error) || "запись не прочиталась" },
      }).page }]);
    return;
  }
  const view = result.body;
  const tasks = view.state && Array.isArray(view.state.proposals) ? view.state.proposals : [];
  const task = tasks.find((p) => p.id === key);
  if (task && task.outcome !== "add") return goDraftInstead(project, id);
  if (task && task.status === "accepted" && task.result && (task.result.ids || []).length) {
    return goTaskInstead(project, task.result.ids[0]);
  }
  const sourceTitle = sourceDraftTitle(record);
  if (draftPreparedDirty.has(id) && preparedDraft.key === id + "/" + key) return;
  sync(groups, [{
    key: "draft-prepared-page",
    sign: [id, key, view.snapshot, JSON.stringify(task), sourceTitle].join("|"),
    make: () => {
      if (!task) {
        return formPage({
          key: "draft-prepared", project, id, num: id,
          crumb: [
            { text: "Доска " + project, go: () => { goKeepingChat(project); } },
            { text: "Черновики", go: () => { goKeepingChat(project + "/drafts"); } },
            { text: id, go: () => { goKeepingChat(project + "/draft/" + id); } },
          ],
          titleText: key, detail: { note: "задача " + key + " в записи " + id + " не найдена" },
        }).page;
      }
      const number = preparedNumber(task);
      const ownKey = id + "/" + key;
      const sourceChip = el("span", "chip");
      const sourceLink = el("button", "linkish", "из " + id + (sourceTitle ? ": " + sourceTitle : ""));
      sourceLink.type = "button";
      sourceLink.addEventListener("click", () => { goKeepingChat(project + "/draft/" + id); });
      sourceChip.append(sourceLink);
      const value = Object.assign({}, task);
      const barrier = /^([^:]+):([\s\S]*)$/.exec(String(value.barrier || ""));
      if (barrier && BARRIER_VALUES.includes(barrier[1].trim())) {
        value.barrier = barrier[1].trim();
        if (barrier[2].trim()) value.text = String(value.text || "").trimEnd() + "\n\nБарьер приёмки: " + task.barrier + "\n";
      }
      const row = {
        id: number, title: task.title || "", type: task.board_type || "task", cost: task.size || "-",
        r_parts: RANK_PARTS.map((_, i) => Number(String(task.rank || "").split("+")[i] || 0)),
        due: task.due || "", control: task.control === "" || task.control == null ? null : task.control,
        accept: task.accept || "agent",
      };
      const accept = acceptChip(row);
      const form = taskForm({
        project, id: number, row,
        detail: { file: "docs/tasks/prepared/" + id + ".md", text: value.text || "", note: "описания нет",
          after: (task.after || []).map((dep) => ({ id: dep })), blocks: [] },
        chips: [sourceChip, preparedStatusChip(task)], tailChips: accept ? [accept] : [],
        capabilities: { work: false, ownChat: false }, localDeps: true,
        dependencies: tasks.filter((p) => p.outcome === "add" && p.status !== "rejected")
          .map((p) => ({ id: preparedNumber(p), number: preparedNumber(p), aliases: [p.id], title: preparedTitle(p),
            route: p.status === "accepted" && p.result && (p.result.ids || []).length
              ? project + "/" + p.result.ids[0] : project + "/draft/" + id + "/prepared/" + p.id })),
        titleRead: !String(task.title || "").trim() ? preparedTitle(task) : "",
        decided: Boolean(task.status),
        edit: !task.status && preparedDraft.key === ownKey && preparedDraft.edit,
        onEdit: (on) => { preparedDraft.key = ownKey; preparedDraft.edit = on; },
        onDirty: (dirty) => { if (dirty) draftPreparedDirty.add(id); else draftPreparedDirty.delete(id); },
        onSave: ({ form }) => {
          const edited = Object.assign({}, value, {
            title: form.title.trim(), text: form.text, board_type: form.type, size: form.cost,
            rank: form.parts.join("+"), due: form.due, control: form.control,
            after: form.after.map((dep) => {
              const pending = tasks.find((p) => p.outcome === "add" && !p.status && preparedNumber(p) === dep);
              return pending ? pending.id : dep;
            }),
            revision: task.revision + 1,
          });
          return savePreparedTask(project, id, view, edited);
        },
        onDrop: () => {
          draftPreparedDirty.delete(id); preparedDraft.edit = false;
          const shown = findKey(groups, "draft-prepared-page");
          if (shown) shown.dataset.psign = "";
          renderDraftPrepared(project, id, task.id).catch(console.error);
        },
      });
      setTimeout(() => form.touch(), 0);
      return form.page;
    },
  }]);
}

// sourceDraftTitle достаёт короткое название записи-источника для ссылки
// сверху экрана задачи (DK-1564): первая непустая строка тела без решёток и
// без повторного ведущего номера записи, утаённая до разумной длины
// многоточием.
function sourceDraftTitle(record) {
  if (!record || !record.ok) return "";
  const line = String(record.body && record.body.text || "").split("\n").map((s) => s.trim()).find((s) => s.length > 0) || "";
  const plain = leadIdTrim(line.replace(/^#+\s*/, ""), record.body.id);
  return plain.length > 48 ? plain.slice(0, 48) + "..." : plain;
}

// Словари коротких свойств записи: источник и доступ называются словами в
// чтении и правке одними и теми же списками, чтобы чип и селект не расходились.
const DRAFT_SOURCE_TITLES = [
  { value: "thought", title: "мысль" }, { value: "meeting", title: "встреча" },
  { value: "mail", title: "почта" }, { value: "messenger", title: "мессенджер" },
  { value: "link", title: "ссылка" },
];
const DRAFT_LOCK_TITLES = [
  { value: "unlocked", title: "обычный" }, { value: "locked", title: "закрытый" },
];

function draftMetadataEditor(base, id, meta, types, disabled) {
  const box = el("div", "draft-meta");
  const row = el("div", "pickrow");
  function field(label, options, value) {
    const wrap = el("label", "pick");
    wrap.append(el("span", "pl", label));
    const select = el("select");
    select.disabled = disabled;
    for (const item of options) {
      const option = el("option", "", item.title);
      option.value = item.value;
      option.selected = item.value === value;
      select.append(option);
    }
    wrap.append(select);
    row.append(wrap);
    return select;
  }
  const kind = field("тип", types.map((t) => ({ value: t.name, title: t.title })), meta.type);
  const source = field("источник", DRAFT_SOURCE_TITLES, meta.source);
  const lock = field("доступ", DRAFT_LOCK_TITLES, meta.lock);
  const save = el("button", "btn", "Сохранить поля");
  save.type = "button";
  save.disabled = disabled || types.length === 0;
  save.addEventListener("click", async () => {
    if (taskDraft.dirty || draftPreparedDirty.has(id)) { sayResult("Сначала сохраните правку записи или задачи", true); return; }
    save.disabled = true;
    const result = await api(base + "/meta", { method: "PUT", body: {
      type: kind.value, source: source.value, lock: lock.value,
    } });
    sayResult(apiSaid(result), !result.ok);
    if (result.ok) await refresh(); else save.disabled = false;
  });
  row.append(save);
  box.append(row);
  return box;
}

async function renderDraft(project, works, id) {
  const groups = document.getElementById("groups");
  const base = "/api/projects/" + encodeURIComponent(project) + "/drafts/" + encodeURIComponent(id);
  // Экран записи собран той же формой, что и экран задачи: та же шапка, та же
  // разметка вместо сырого текста, те же кнопки режимов справа. Выключены у
  // него ранг, зависимости и поля строки доски: их запись получит только от
  // груминга, и показывать их пустыми не за чем.
  const text = await api(base);
  const preparedResult = await api(base + "/prepared");
  const typeResult = await api("/api/projects/" + encodeURIComponent(project) + "/drafts/types");
  const draftTypes = typeResult.ok && Array.isArray(typeResult.body.types) ? typeResult.body.types : [];
  // Груминг кончился заведением задачи, пока форма была открыта: записи в
  // накопителе больше нет, и формы черновика для этого ID тоже. Экран уходит на
  // форму задачи, как экран задачи уходит на запись в обратную сторону. Правка
  // в поле тут не сторож: файл, которому она предназначалась, уже унесён
  // разбором, и держать её на экране значило бы обещать сохранение, которого не
  // будет.
  if (!text.ok && text.body && text.body.task) {
    if (taskDraft.id === id) { taskDraft.dirty = false; taskDraft.edit = false; }
    return goTaskInstead(project, text.body.task);
  }
  const running = draftGrooming(works, id);
  const history = preparedResult.ok && preparedResult.body.state && preparedResult.body.state.state === "history";
  // Конец груминга виден без перезагрузки страницы: пока разбор идёт, экран
  // сам дожидается исхода опросом, и пометка уходит вместе с его приходом.
  // Опрос стоит до сторожа правки: иначе он глох бы на время редактирования.
  if (running) watchRunning();
  // В поле лежит правка: перерисовка по фокусу окна стёрла бы её, и экран
  // остаётся как есть.
  if ((taskDraft.id === id && taskDraft.dirty) || draftPreparedDirty.has(id)) return;
  const said = text.ok ? String(text.body.text || "") : "";
  // База правки приезжает тем же ответом, что и текст: она уедет обратно с
  // сохранением, и разошедшуюся ручка отобьёт вместо тихого затирания.
  const hash = (text.ok && text.body.hash) || "";
  // Ожидание разговора приезжает тем же ответом, что и текст записи: его считает
  // сервер по признаку ожидания, как и у строки доски.
  const waiting = (text.ok && text.body.waiting) || null;
  // Замок редактора (решение 3 LLD DK-354): пока разбор идёт, запись
  // принадлежит агенту, он её читает и уносит исходом, и правка человека либо
  // пропала бы под ним, либо сделала бы исход ответом не на тот текст.
  // Отпирает замок живое ожидание: агент спит в инструменте ожидания, файла не
  // трогает, и ответ правкой текста это законная дорога. Тем же правилом
  // отвечает и ручка, замок экрана тут не единственный сторож.
  const locked = history || (running && !waiting);
  sync(groups, [{
    key: "draft-page",
    sign: [id, said, hash, running, locked, text.body.error || "", JSON.stringify(waiting), JSON.stringify(draftTypes), JSON.stringify(preparedResult.body),
      text.ok ? [text.body.groomed, text.body.groom_error, text.body.ideas_total, text.body.ideas_undecided].join(",") : ""].join("|"),
    make: () => {
      const form = { text: said };
      const chips = [el("span", "chip", history ? "История разбора" : "черновик")];
      if (running) chips.push(el("span", "chip c-run", "груминг идёт"));
      // Разбор спросил и ждёт ответа: чип тот же, что у строки накопителя и у
      // строки доски. Кружка на кнопке чата тут больше нет, он дублировал этот
      // же чип (замечание пользователя).
      const waits = waitChip({ waiting });
      if (waits) chips.push(waits);
      // Дата правки переехала сюда из колонки списка (DK-1564, утверждённый
      // макет): день стоит в строке статуса, а точное время с давностью
      // подсказкой, теми же словами, что и даты доски.
      if (text.ok && text.body.moved) {
        chips.push(withTip(el("span", "stale dashed", whenShort(text.body.moved)),
          whenTip(text.body.moved_at || text.body.moved)));
      }
      // Компактные метки записи в чтении (DK-1564, утверждённый макет): тип,
      // источник и доступ стоят чипами в строке статуса, а селекты правки
      // приходят карандашом вместе с остальными полями.
      const metaNow = text.ok ? {
        type: text.body.type || "task", source: text.body.source || "thought", lock: text.body.lock || "unlocked",
      } : null;
      const metaChips = [];
      if (metaNow) {
        const typeTitle = (draftTypes.find((t) => t.name === metaNow.type) || {}).title || metaNow.type;
        const sourceTitle = (DRAFT_SOURCE_TITLES.find((s) => s.value === metaNow.source) || {}).title || metaNow.source;
        const lockTitle = (DRAFT_LOCK_TITLES.find((s) => s.value === metaNow.lock) || {}).title || metaNow.lock;
        for (const pair of [["тип", typeTitle], ["источник", sourceTitle], ["доступ", lockTitle]]) {
          const chip = el("span", "chip", pair[0] + ": " + pair[1]);
          metaChips.push(chip);
          chips.push(chip);
        }
      }
      const metaEditor = metaNow ? draftMetadataEditor(base, id, metaNow, draftTypes, locked) : null;
      if (metaEditor) metaEditor.hidden = true;
      const actions = [];
      // Вход в разговор тут один: у разобранной записи его держит кнопка
      // «Чат разбора» в ряду действий, а значок чата в шапке убран; пока
      // разбор идёт или ещё не начинался, дверь остаётся за значком, как у
      // строк задач. Прежде кнопка и значок стояли рядом и вели в один чат,
      // и две двери в одну комнату человек читал как две разные (замечание
      // пользователя).
      if (history) {
        const talk = barBtn("btn", "Чат разбора", "i-chat");
        talk.addEventListener("click", () => { openChat(chatAddr(project, id)); });
        actions.push(talk);
      } else if (running) {
        // Забрать запись у агента больше нечем, и стоп стоит тут же, в ряду
        // кнопок шапки: прежде под него уходила отдельная карточка во всю
        // полосу, а слова её дублировали чип «груминг идёт» (замечание
        // пользователя). Значок без подписи, как у чата и режима чтения рядом,
        // слово ушло в подсказку.
        const stop = withTip(el("button", "btn btn-danger btn-ico dstop"),
          "Стоп: " + STOP_TIP);
        stop.append(icon("i-stop"));
        stop.setAttribute("aria-label", "Стоп");
        stop.addEventListener("click", () => { stopRun(project, id).catch(console.error); });
        actions.push(stop);
      } else if (text.ok && text.body.groomed) {
        // Разбор записи уже шёл (DK-1564, утверждённая поправка): кнопка при
        // любом числе неразобранных мыслей открывает чат разбора этой записи,
        // а не поднимает новую ходку с формы. Неразобранные мысли разбираются
        // из этого же чата, и первый разбор нового черновика остаётся ниже.
        // Адрес разговора это сама запись, и вход в состоявшийся чат второго
        // адреса не заводит.
        const pending = Number(text.body.ideas_undecided) > 0;
        const talk = barBtn("btn btn-acc", "Чат разбора", "i-chat");
        withTip(talk, text.body.groom_error
          ? "Разбор завершился ошибкой: повторить его можно в чате записи."
          : pending
          ? "Разбор записи уже шёл: неразобранные мысли разбираются разговором в чате записи."
          : "Разбор записи уже шёл и неразобранных мыслей нет: продолжайте разговор в чате записи.");
        talk.addEventListener("click", () => { openChat(chatAddr(project, id)); });
        actions.push(talk);
      } else {
        // Сюда черновик попадает, пока разбор ни разу не шёл: после первого
        // разбора вход с формы всегда открывает чат записи (DK-1564,
        // утверждённая поправка), и вторую ходку с формы не поднять.
        // Исход записи стоит группой в меню составной кнопки (DK-1043):
        // выбор решает, продолжит ли поднятая сессия конвейером задачи после
        // строки на доске, либо разбор кончается ей одной, как раньше.
        // Отдельного селекта рядом с кнопкой нет: два органа управления на
        // одно действие приёмка отклонила первым кругом. Подпись кнопки и
        // подсказка следуют выбору без похода на сервер: оба заказа уже
        // приехали текстом записи.
        let groomMode = DRAFT_MODE_GROOM;
        let groomBtn = null;
        const groomOrder = (mode) => (text.ok
          ? (mode === DRAFT_MODE_RUN ? text.body.orderRun : text.body.order) || ""
          : "");
        const groomTip = (mode) => (groomOrder(mode) ? "Заказ агенту: «" + groomOrder(mode) + "»." : "");
        const groom = runControl(project, id,
          (label) => { groomBtn = barBtn("btn btn-acc", label, "i-play"); return groomBtn; },
          "Разобрать", false, groomTip(groomMode),
          "", "",
          // Несохранённая правка уезжает на диск до подъёма разбора: иначе
          // агент прочитал бы старый текст, и потеря была бы молчаливой.
          (harness, tier, mode, effort) => (form.text !== said
            ? saveDraftText(project, id, form.text, hash)
            : Promise.resolve(true))
            .then((ok) => ok && groomDraft(project, id, "", harness, tier, mode, effort))
            .then((ok) => {
              if (ok) refresh().catch(console.error);
              return ok;
            }),
          { list: harnessTiers(), now: RUN_TIER, auto: true },
          {
            list: DRAFT_MODE_LABELS,
            now: groomMode,
            verb: (v) => (v === DRAFT_MODE_RUN ? "Выполнить" : "Грумить"),
            tell: (v) => {
              groomMode = v;
              if (groomBtn) withTip(groomBtn, groomTip(v));
            },
          });
        actions.push(groom);
      }
      const prepared = preparedResult.ok ? preparedResult.body : null;
      const hasResults = prepared && (String(prepared.conclusion || "").trim() ||
        (prepared.state && (prepared.state.proposals || []).length));
      const resultBlocks = hasResults ? [draftConclusion(project, prepared), draftPreparedComp(project, prepared)] : [];
      const analysis = prepared && prepared.state && prepared.state.analysis;
      if (!hasResults && (analysis === "empty" || analysis === "error")) {
        resultBlocks.push(el("div", "hint", analysis === "error"
          ? "Не удалось разобрать запись. Можно повторить разбор."
          : "Разбор ничего не подготовил. Обсудите с агентом, что нужно уточнить."));
      }
      const pending = prepared && prepared.state && (prepared.state.proposals || []).some((p) => !p.status);
      let accepting = false;
      const accept = !history && pending ? barBtn("btn btn-acc", "Подтвердить разбор", "i-done") : null;
      const reason = el("div", "hint");
      const approvalGuard = () => {
        if (!accept) return;
        const why = accepting ? "Подтверждение разбора идёт" : form.text !== said || draftPreparedDirty.has(id)
          ? "Сначала сохраните правку записи или задачи"
          : running || prepared.ready ? "" : prepared.reason || "Разбор ещё не готов к подтверждению";
        accept.disabled = running || Boolean(why);
        reason.textContent = why;
        reason.hidden = !why;
      };
      if (accept) {
        accept.addEventListener("click", async () => {
          approvalGuard();
          if (accept.disabled) return;
          accepting = true;
          approvalGuard();
          try {
            if (await confirmDraftPrepared("/api/projects/" + encodeURIComponent(project), [prepared])) {
              await goKeepingResult(project + "/drafts");
            }
          } finally {
            accepting = false;
            approvalGuard();
          }
        });
        for (const action of actions) {
          if (action.querySelector(".lb") && action.querySelector(".lb").textContent === "Чат разбора") {
            action.className = "btn btn-ico";
            action.querySelector(".lb").hidden = true;
          }
        }
        actions.unshift(accept);
        approvalGuard();
      }
      return formPage({
        key: "draft", project, id,
        // Дорога на доску была только через накопитель, и с экрана записи её не
        // было вовсе.
        crumb: [
          { text: "Доска " + project, go: () => { goKeepingChat(project); } },
          { text: "Черновики", go: () => { goKeepingChat(project + "/drafts"); } },
        ],
        num: id,
        // Заголовок записи это её первая строка, и правят его в самом тексте.
        // Повторный ведущий номер срезается: в списке он стоит своей колонкой.
        titleText: leadIdTrim((said.split("\n").find((ln) => ln.trim()) || id).replace(/^#+\s*/, ""), id),
        // Пропавший файл это не поломка экрана, а след исхода: груминг мог
        // увести запись строкой, припиской или удалением.
        detail: { file: text.ok ? text.body.file || "" : "", text: said,
          note: text.ok ? "запись пуста" : text.body.error || "текст записи не прочитался" },
        form, chips, actions,
        fileCaption: "Описание",
        afterChips: [reason].concat(resultBlocks, metaEditor ? [metaEditor] : []),
        // Поле мысли стоит после описания и оформлено как поле, а не как
        // белая сыпь над текстом записи (DK-1564, утверждённый макет).
        extra: text.ok && !history && text.body.ideas_allowed ? [draftIdeaBox(project, id, locked)] : [],
        // Значок чата в шапке остаётся рабочим входом, пока на форме нет
        // подписанной кнопки чата: у разбора без прошедшей ходки и под идущим
        // разбором дверь одна, а у разобранной записи её закрывает «Чат
        // разбора» в действиях.
        has: { file: true, pencil: !locked, read: true,
          chat: !history && !(text.ok && text.body.groomed && !running) },
        penLabel: "Править запись",
        // Причина замка живёт подсказкой погашенного карандаша: пропавшая
        // кнопка читалась бы поломкой экрана, а карточки с этими словами на
        // экране больше нет.
        penOff: history ? "Разбор завершён, исходник сохранён в истории" : locked ? "Правка заперта: разбор идёт, запись у агента. "
          + "Вернуть её можно стопом." : "",
        edit: taskDraft.id === id && taskDraft.edit && !locked,
        onEdit: (on) => {
          taskDraft.id = id;
          taskDraft.edit = on;
          // Метки чтения и селекты правки меняются местами в один ход
          // карандаша: держать оба вида сразу значило править вслепую.
          if (metaEditor) metaEditor.hidden = !on;
          for (const chip of metaChips) chip.hidden = on;
        },
        check: () => {
          const dirty = form.text !== said;
          taskDraft.id = id;
          taskDraft.dirty = dirty;
          approvalGuard();
          return { dirty, refusal: form.text.trim() ? "" : "пустой текст затёр бы запись черновика" };
        },
        onSave: () => { saveDraftText(project, id, form.text, hash).catch(console.error); },
        onDrop: () => {
          taskDraft.dirty = false;
          taskDraft.edit = false;
          // Отпечаток снимается руками: данные с сервера те же, и без этого
          // перерисовка оставила бы на экране прежний узел вместе с брошенной
          // правкой в поле.
          const shown = findKey(document.getElementById("groups"), "draft-page");
          if (shown) shown.dataset.psign = "";
          renderDraft(project, works, id).catch(console.error);
        },
      }).page;
    },
  }]);
}

// Экран заведения (#проект/new) по макету «07 Заведение»: форма одна на оба
// случая и повторяет правку задачи, те же поля в том же порядке и та же сумма
// ранга. Переключатель наверху меняет только то, куда ляжет написанное. В
// режиме черновика поля не прячутся, а гасятся с подписью, кто их заполнит:
// перестроенная форма скрывала бы от человека, чего черновик лишён.
// Подписей под формой заведения больше нет ни у черновика, ни у задачи. Они
// пересказывали устройство (куда ляжет файл, кто выдаст ID, что откроется
// после записи) и объясняли кнопки, чьи подписи и без того их называют
// (замечание пользователя). Пометка про то, что черновику доступен только
// груминг, тоже снята: кнопка «Сохранить и выполнить» берёт его в работу
// сразу, и пометка говорила неправду (DK-447, приписанный черновик DK-1252).
const NEW_PLACEHOLDER = "Что нужно сделать и зачем";

// Черновик пишется по SCQA, и наименование с описанием стоят на форме
// раздельными полями. Прежде поле было одно, наименованием считалась его
// первая строка, и без двух пустых строк над шаблоном кнопка «Сохранить» гасла
// молча, не говоря почему (черновик DK-1252). Наименование это короткая строка
// без разметки, описание приходит в поле готовым шаблоном подразделов третьего
// уровня с пустыми местами под текст. Полей на каждый раздел описания форма не
// заводит: «нужно было просто в поле редактирования вставить шаблон с
// разделами, а пользователь сам заполнит их, так гораздо гибче» (решение
// пользователя). Написанное в шаблоне человек волен править как угодно: снять
// раздел, добавить свой, писать сплошным текстом. Размеченный текст утилита
// записи кладёт как есть.
const DRAFT_TEMPLATE = ["### Ситуация", "", "", "### Осложнение", "", "",
  "### Вопрос", "", "", "### Гипотеза", ""].join("\n");
// Подписи полей черновика стоят на верхней границе рамки самих полей (макет
// DK-447): подсказки внутри полей сняты, рамка отличает поле от фона и без них.
const TASK_TEMPLATE = ["## Что происходит", "", "", "## Чего хотим", "", "",
  "## DoD", "", "- ", "", "## Ранг", "", "- Серьёзность: ",
  "- Ценность: ", "- Неопределённость: ", "- Поправка на баг: ", "- Рычаг: "].join("\n");
const DRAFT_TITLE_LABEL = "Наименование черновика";
const DRAFT_BODY_LABEL = "Описание";
// Порог наименования держит и утилита записи (TASKFORM.md, раздел «Первая
// строка»), но узнавать о нём после похода на сервер поздно: тот же рубеж
// стоит на самой форме.
const DRAFT_TITLE_LIMIT = 72;

// Рубеж формы черновика ровно тот же, что у утилиты записи: непустое
// наименование не длиннее потолка. Описание формой не проверяется: человек
// правит шаблон руками, и отбивать запись за снятый раздел значило бы спорить
// с его же правкой (решение пользователя). Отказ подсвечивает само поле и
// стоит под ним, а не припиской под кнопками, и фраза у него универсальная для
// любого поля формы (макет DK-447). Пустое наименование подсвечивается только
// после попытки записи: нетронутое поле молчит, пока сохранить не попробовали,
// а порог длины работает сразу и называет живой счётчик.
function draftFormRefusal(form) {
  const title = String(form.title || "").trim();
  if (!title) return form.tried ? "поле обязательно для заполнения" : "";
  if (title.length > DRAFT_TITLE_LIMIT) {
    return "превышена допустимая длина поля (" + title.length + " из " + DRAFT_TITLE_LIMIT + ")";
  }
  return "";
}
// Вид приёмки выбирается закрытым списком, а не текстом: свободный ввод на
// телефоне дороже двух тапов, а значения всего три (DK-301).
const ACCEPT_VALUES = ["agent", "mixed", "user"];
// Шесть барьеров закрыты LLD DK-292 (решение 1): ключ едет в --barrier как
// есть. Первый пункт списка остаётся пустым: pickField выбирает первый пункт
// сам, и без пустого «выбрать барьер» неотправленная форма уезжала бы
// барьером «глаза», которого человек не называл.
const BARRIER_PLACEHOLDER = "выбрать барьер";
// Уровень разбора спрашивается прямо на записи (DK-520): груминг заходит по
// накопителю сверху, и метка, поставленная им, появлялась бы тогда, когда
// разбор уже идёт. Значение по умолчанию средний: обычная очередь.
const PRIO_VALUES = ["high", "mid", "low"];
// Подсказка уровня стоит за значком информации рядом со списком (макет DK-447):
// прежняя приписка под списком пересказывала всю шкалу и занимала строку, а
// спрашивает человек о смысле уровня, не о его значениях.
const PRIO_HINT = "Определяет важность черновика и порядок его разбора в будущем.";
const ACCEPT_HINT = "Вид приёмки решает, кто проверяет задачу: агентский вид " +
  "закрывается прогоном, у остальных часть шагов остаётся человеку.";
const ACCEPT_BARRIER_HINT = "Барьер называется из шести, и у каждого своя причина: " +
  "без названного барьера вид не поднимается.";

// Поля формы переживают перерисовку: доска перечитывается по фокусу окна, и
// без этого набранный текст пропадал бы при первом же переключении на другое
// окно. Форма одна на экран, как и черновик экрана задачи. Поле написанного
// тоже одно: у задачи это заголовок строки, у черновика текст записи, и
// переключатель их не теряет.
const newForm = { project: "", draft: false, title: "", body: "", type: "task", cost: "-",
  parts: [0, 0, 0, 0, 0], accept: "agent", barrier: "", reason: "", prio: "mid",
  seeded: false, tried: false, mode: DRAFT_MODE_GROOM };

function resetNewForm(project) {
  newForm.project = project;
  newForm.draft = false;
  newForm.title = "";
  newForm.body = "";
  newForm.type = "task";
  newForm.cost = "-";
  newForm.parts = [0, 0, 0, 0, 0];
  newForm.accept = "agent";
  newForm.barrier = "";
  newForm.reason = "";
  newForm.prio = "mid";
  newForm.seeded = false;
  newForm.tried = false;
  newForm.mode = DRAFT_MODE_GROOM;
}

// Форма набрана хоть чем-то: пустую закрываем молча, а над набранной сперва
// спрашиваем. Мера тут одна на оба вида, поля чужого вида стоят нетронутыми.
function newFormFilled() {
  if (newForm.draft) {
    const title = String(newForm.title || "").trim();
    const body = String(newForm.body || "");
    // Шаблон разделов сам по себе не написанное: форма с одним шаблоном в
    // описании и пустым наименованием закрывается молча, как закрывалась
    // пустая.
    return title !== "" || (body.trim() !== "" && body !== DRAFT_TEMPLATE);
  }
  const text = String(newForm.title || "");
  if (text.trim() || (newForm.body.trim() && newForm.body !== TASK_TEMPLATE)) return true;
  return newForm.type !== "task" || newForm.cost !== "-" ||
    newForm.parts.some((n) => Number(n) !== 0) ||
    newForm.accept !== "agent" || Boolean(newForm.barrier) ||
    Boolean(String(newForm.reason || "").trim());
}

// Отправка гасит кнопки на время запроса: повторное нажатие на медленной
// связи заводило бы вторую строку тем же текстом, а откатить это нечем.
async function sendNew(btns, call) {
  for (const b of btns) b.disabled = true;
  try {
    return await call();
  } finally {
    for (const b of btns) b.disabled = false;
  }
}

// Заведение записи и заведение строки это одна ручка POST с разным адресом и
// разным телом: складывать их в одну функцию с флагом незачем, а переписывать
// поход на сервер дважды тем более.
async function makeNew(project, tail, body, btns, saying) {
  sayResult(saying);
  return sendNew(btns, async () => {
    const r = await api("/api/projects/" + encodeURIComponent(project) + tail,
      { method: "POST", body });
    sayResult(apiSaid(r), !r.ok);
    return r.ok ? r.body : null;
  });
}

// Разговор, из которого оформляют черновик: свободная беседа панели без
// привязки к записи становится основным чатом новой записи, и журнал
// назначений получает строку с источником «оформление» (LLD DK-1422).
// Адрес называет сам разговор, а состояние панели подтверждает его свободу:
// чат задачи, конвейер и общий чат доски записью не завладевают, и чужая
// вкладка без панели своей беседы не дарит.
function chatDecorSource() {
  const addr = route().chat || "";
  if (!addr || chatIsNew(addr) || chatIsTask(addr) || addr === CHAT_BOARD) return "";
  const sid = addr.includes(CHAT_PROJ_SEP) ? chatAddrParts("", addr).addr : addr;
  if (chatShown.sid !== sid || chatShown.task) return "";
  return sid;
}

function makeDraft(project, title, draftBody, prio, btns) {
  return makeNew(project, "/drafts",
    { title, body: draftBody, prio, chat: chatDecorSource() }, btns, "запись черновика...");
}

function makeTask(project, body, btns) {
  return makeNew(project, "/tasks", body, btns, "заведение задачи...");
}

// kind это вид заводимого: draft либо task. Форма собирается только своими
// полями, и переключателя над ней больше нет: вид выбран до неё, на своём
// экране.
function renderNew(project, kind) {
  const groups = document.getElementById("groups");
  groups.replaceChildren();
  if (newForm.project !== project) resetNewForm(project);
  newForm.draft = kind === "draft";

  const draft = newForm.draft;
  // Шаблон разделов встаёт в описание один раз, при заходе на форму. Экран
  // перечитывается по фокусу окна, и класть шаблон каждой перерисовкой значило
  // бы возвращать его в очищенное рукой поле, споря с человеком. Наименование
  // шаблоном не затрагивается: оно остаётся отдельным коротким полем.
  const seeded = !newForm.seeded && !newForm.body.trim();
  if (!newForm.seeded) {
    if (seeded) newForm.body = draft ? DRAFT_TEMPLATE : TASK_TEMPLATE;
    newForm.seeded = true;
  }

  // Уровень стоит у самого верха формы: это единственное, что черновик
  // спрашивает сверх наименования с описанием (DK-520). Строка одна: подпись,
  // список и значок информации, а прежняя приписка под списком снята (макет
  // DK-447).
  const draftLead = [];
  let xbtn = null;
  let askScrim = null;
  if (draft) {
    // Крестик выхода стоит в правом верхнем углу (макет DK-447, состояние 5) и
    // заменяет прежнюю кнопку «Не записывать» в полосе действий: решение
    // «записать или уйти» больше не делит одну полосу с кнопками записи.
    const xbar = el("div", "xbar");
    xbtn = el("button", "xbtn");
    xbtn.type = "button";
    xbtn.setAttribute("aria-label", "закрыть форму записи");
    xbtn.append(icon("close"));
    xbar.append(xbtn);
    draftLead.push(xbar);

    const prioRow = el("div", "lvlrow");
    prioRow.append(el("span", "flab", "Уровень разбора:"));
    const prioPick = pickField("", PRIO_VALUES, newForm.prio, (v) => {
      newForm.prio = v;
      view.touch();
    });
    prioPick.querySelector("select").setAttribute("aria-label", "уровень разбора записи накопителя");
    prioRow.append(prioPick);
    // Подсказка раскрывается тапом по значку, а не наведением: форму держит
    // телефон, а палец наведение не держит.
    const infoWrap = el("span", "infowrap");
    const infoBtn = el("button", "infobtn", "i");
    infoBtn.type = "button";
    infoBtn.setAttribute("aria-label", "что значит уровень разбора");
    const prioTip = el("div", "itip", PRIO_HINT);
    prioTip.hidden = true;
    let tipHeld = null;
    const shutTip = () => {
      prioTip.hidden = true;
      infoBtn.classList.remove("on");
      tipHeld = null;
    };
    infoBtn.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (tipHeld) {
        popupDrop(tipHeld);
        shutTip();
        return;
      }
      popupsShut(null);
      prioTip.hidden = false;
      infoBtn.classList.add("on");
      tipHeld = popupHold(infoWrap, shutTip);
    });
    infoWrap.append(infoBtn, prioTip);
    prioRow.append(infoWrap);
    draftLead.push(prioRow);

    // Вопрос выхода карточкой под крестиком, с затемнением формы: ответ
    // «текст будет утерян» должен быть виден глазами, а не спрятан в подписи
    // кнопки (макет DK-447, состояние 5).
    askScrim = el("div", "xscrim");
    askScrim.hidden = true;
    const ask = el("div", "xask");
    ask.append(el("p", "", "Текст черновика будет утерян. Продолжить?"));
    const askRow = el("div", "xrow");
    const askLeave = el("button", "btn btn-leave", "Не записывать");
    const askStay = el("button", "btn", "Остаться");
    askRow.append(askLeave, askStay);
    ask.append(askRow);
    askScrim.append(ask);
    xbtn.addEventListener("click", () => { leaveNew(xbtn); });
    askLeave.addEventListener("click", () => { leaveNew(null); });
    askStay.addEventListener("click", () => { stayNew(); });
    // Клик мимо карточки это «остаться»: вопрос закрывается, форма стоит.
    askScrim.addEventListener("click", (ev) => {
      if (!ev.target || ev.target === askScrim) stayNew();
    });
  }

  // Описание черновика это второе поле формы записи, в такой же рамке с
  // подписью в грани (макет DK-447) и растущее по высоте от текста: разметку
  // подразделов утилита записи узнаёт сама (DK-1252).
  const bodyField = el("fieldset", "dfield");
  bodyField.append(el("legend", "", DRAFT_BODY_LABEL));
  const bodyArea = el("textarea", "tbig");
  bodyArea.rows = 1;
  bodyArea.value = newForm.body || "";
  bodyArea.setAttribute("aria-label", draft ? "описание черновика" : "описание задачи");
  const fitBody = () => {
    bodyArea.style.height = "auto";
    if (bodyArea.scrollHeight) bodyArea.style.height = bodyArea.scrollHeight + "px";
  };
  bodyArea.addEventListener("input", () => { newForm.body = bodyArea.value; fitBody(); view.touch(); });
  setTimeout(fitBody, 0);
  bodyField.append(bodyArea);

  // Вид приёмки, барьер и причина (DK-301): вид закрытым списком из трёх,
  // барьер из шести показывается только у не агентского вида, и причина без
  // него не пишется. Списки и на телефоне остаются нативными select: два тапа
  // это вся работа, которую тут можно сделать всерьёз.
  const card = el("div", "card");
  const box = el("div", "nfbody");
  card.append(box);
  const acceptBox = el("div", "accbox");
  const acceptPick = pickField("вид приёмки", ACCEPT_VALUES, newForm.accept, (v) => {
    newForm.accept = v;
    if (v === "agent") newForm.barrier = "";
    view.touch();
  });
  acceptPick.querySelector("select").setAttribute("aria-label", "вид приёмки задачи");
  acceptBox.append(acceptPick);
  const barrierPick = pickField("барьер", BARRIER_VALUES, newForm.barrier, (v) => {
    newForm.barrier = v;
    view.touch();
  });
  const barrierSel = barrierPick.querySelector("select");
  barrierSel.firstElementChild.textContent = BARRIER_PLACEHOLDER;
  barrierSel.setAttribute("aria-label", "барьер приёмки");
  acceptBox.append(barrierPick);
  const barrierHint = el("div", "hint", ACCEPT_BARRIER_HINT);
  const reasonField = el("div", "");
  reasonField.append(el("span", "flab", "Почему обход не годится"));
  const reason = el("input");
  reason.type = "text";
  reason.value = newForm.reason;
  reason.placeholder = "что мешает проверить агенту";
  reason.setAttribute("aria-label", "причина непригодности обхода");
  reason.addEventListener("input", () => { newForm.reason = reason.value; view.touch(); });
  reasonField.append(reason);
  // Подписи про бакет P на форме нет: самого бакета тут не показано, ставить
  // его нечем, и надпись отвечала на незаданный вопрос. Вид приёмки с барьером
  // остаётся подписан: он решает, кто будет проверять работу, и по одному
  // слову в списке этого не прочесть.
  box.append(acceptBox, el("div", "hint", ACCEPT_HINT), barrierHint, reasonField);

  let view = null;
  // Уход с формы. Пустая форма закрывается сразу, набранная спрашивает второй
  // раз, как спрашивает снятие сессии: написанное не должно пропадать от
  // промаха по кнопке или по клавише. У черновика выход это крестик в углу, и
  // вопрос потери стоит карточкой под ним (макет DK-447, состояние 5), у
  // задачи осталась кнопка в полосе действий.
  let quitArmed = false;
  const stayNew = () => {
    quitArmed = false;
    if (askScrim) askScrim.hidden = true;
    if (xbtn) xbtn.classList.remove("on");
  };
  const leaveNew = (btn) => {
    if (newFormFilled() && !quitArmed) {
      quitArmed = true;
      if (draft) {
        xbtn.classList.add("on");
        askScrim.hidden = false;
        return;
      }
      if (btn) {
        btn.classList.add("armed");
        btn.rename("Задача не заведена, выйти?");
      }
      return;
    }
    resetNewForm(project);
    // Возврат туда, откуда пришли: черновик заводят из накопителя, задачу с
    // доски.
    goKeepingChat(draft ? project + "/drafts" : project);
    refresh().catch(console.error);
  };
  // Обе кнопки записи ходят одной ручкой и расходятся только дорогой после
  // неё. «Сохранить» возвращает в накопитель, и следующая запись начинается
  // оттуда же, с плюса на списке. «Сохранить и грумить» либо «Сохранить и
  // выполнить» поднимает разбор без лишних вопросов и открывает экран
  // записи, где виден его ход. Исход, подписку и ярус называет меню составной
  // кнопки (DK-1043). У «Сохранить» mode это false, и подъёма он не просит
  // вовсе.
  const saveDraft = (mode, harness, tier, effort) => {
    // Нажатая кнопка записи включает подсветку обязательного поля: до неё
    // пустое наименование молчит и только гасит кнопки (макет DK-447,
    // состояние 2).
    newForm.tried = true;
    if (draftFormRefusal(newForm)) {
      view.touch();
      return;
    }
    // Заголовок и тело уезжают раздельно, разметку разделов внутри тела
    // утилита записи узнаёт сама, а снятый или добавленный рукой раздел это
    // дело автора.
    const title = newForm.title.trim();
    const draftBody = String(newForm.body || "");
    const btns = [view.save, view.saveMore].filter(Boolean);
    makeDraft(project, title, draftBody, newForm.prio, btns).then(async (done) => {
      if (!done) return;
      resetNewForm(project);
      // Записанное ищут в накопителе, и метка ведёт туда глаз: свежая запись
      // оказывается не там, куда человек смотрит.
      freshRow = done.id || "";
      if (mode && done.id) {
        await groomDraft(project, done.id, project + "/draft/" + done.id, harness || "", tier || "", mode, effort);
        return;
      }
      goKeepingChat(project + "/drafts");
      await refresh();
    }).catch(console.error);
  };
  view = formPage({
    key: "new", project, id: "",
    // Крошки «Доска <проект>» у формы нет: она вела туда же, куда ведёт шапка
    // страницы, и дорога назад стояла на экране дважды (замечание
    // пользователя).
    // У черновика на экране только он сам: ни карточки приёмки, ни полей
    // строки доски. У задачи наоборот, ни слова про груминг.
    lead: draft ? draftLead : [], extra: draft ? [] : [card],
    // Описание черновика встаёт сразу под наименованием, отдельным полем
    // формы в такой же рамке, а не общим текстом с ним (DK-1252, макет DK-447).
    afterChips: [bodyField],
    // Форма заведения это та же правка задачи с пустыми полями: правка тут
    // включена всегда, и выключать её нечем, экран для неё и открыт.
    has: draft ? { title: true } : { title: true, type: true, cost: true, rank: true },
    // Подпись наименования черновика стоит на верхней границе рамки поля,
    // подсказка внутри поля снята (макет DK-447). У задачи подпись осталась
    // подсказкой внутри поля, как была.
    titleLegend: draft ? DRAFT_TITLE_LABEL : "", titleTall: !draft,
    titleLabel: draft ? "наименование черновика" : "заголовок задачи",
    titleHint: draft ? "" : NEW_PLACEHOLDER,
    form: newForm, edit: true, always: true,
    // Полоса действий черновика без карточки: рамки полей и так держат форму,
    // и кнопки стоят прямо на них (макет DK-447).
    flatBar: draft,
    saveLabel: draft ? "Сохранить" : "Завести задачу",
    // У черновика кнопок сохранения две, и расходятся они только дорогой
    // после записи (LLD DK-354, решение 5). Промежуточной карточки с
    // «Записать ещё» и «На доску» между ними нет: обе её дороги закрыты
    // возвратами самих кнопок.
    // Вторая кнопка собрана составной, той же формой, что у экрана записи:
    // меню несёт исход записи, а с подпиской и ярусом выбирают там же, а не
    // селектом рядом (DK-1043).
    saveMore: draft
      ? {
        label: "Сохранить и " + draftModeVerb(newForm.mode),
        tiers: { list: harnessTiers(), now: RUN_TIER, auto: true },
        modes: {
          list: DRAFT_MODE_LABELS,
          now: newForm.mode,
          verb: (v) => "Сохранить и " + draftModeVerb(v),
          tell: (v) => { newForm.mode = v; },
        },
        onSave: (harness, tier, mode, effort) => { saveDraft(mode, harness, tier, effort); },
      }
      : null,
    // Кнопка «Не заводить» осталась только у задачи: у черновика выход это
    // крестик в углу формы, и полоса действий несёт одни кнопки записи.
    quitLabel: "Не заводить",
    onQuit: draft ? null : (btn) => { leaveNew(btn); },
    actions: [],
    check: () => {
      if (view) paint();
      // Рубежи те же, что у ручек: поправка на баг не про новую работу, строки
      // без заголовка и черновика без текста не бывает, а у не агентского вида
      // барьер обязателен.
      if (newForm.draft) {
        // Отказ черновика подсвечивает рамку наименования на месте и молчит в
        // полосе кнопок (макет DK-447). Кнопки гасит и пустая нетронутая
        // форма, и показанный отказ: порог длины виден сразу, обязательность
        // после первой попытки записи.
        const err = draftFormRefusal(newForm);
        if (view && view.titleFrame) view.titleFrame.classList.toggle("err", Boolean(err));
        if (view && view.titleMsg) view.titleMsg.textContent = err;
        return { dirty: true, refusal: "", off: !newFormFilled() || Boolean(err) };
      }
      return { dirty: true, refusal: draftRefusal(newForm, null) ||
        (newForm.accept !== "agent" && !newForm.barrier
          ? "у не агентского вида назван барьер из шести: без него приёмка повисает без причины"
          : "") };
    },
    onSave: () => {
      if (newForm.draft) {
        saveDraft(false);
        return;
      }
      const text = newForm.title.trim();
      if (!text) return;
      const send = view.save;
      const body = {
        title: text,
        body: newForm.body,
        type: newForm.type,
        cost: newForm.cost,
        r_parts: newForm.parts.map(Number),
        accept: newForm.accept,
      };
      if (newForm.accept !== "agent") {
        body.barrier = newForm.barrier;
        body.reason = newForm.reason.trim();
      }
      makeTask(project, body, [send]).then(async (done) => {
        if (!done) return;
        resetNewForm(project);
        // Заведённая строка открывается с сохранённой постановкой. Возврат
        // на доску получает свежий список с этой строкой.
        freshRow = done.id || "";
        if (!done.id) {
          renderNew(project);
          return;
        }
        goKeepingChat(project + "/" + done.id);
        // Перерисовка идёт своим ходом, а не событием адреса: адрес меняется не
        // всегда (заводили со своего же экрана), и тогда события не приходит
        // вовсе, а экран остаётся с прежними данными (замечание пользователя
        // про «приходится обновлять страницу»).
        await refresh();
      }).catch(console.error);
    },
  });
  groups.append(view.page);
  // Вопрос выхода накрывает затемнением саму форму, а не экран: карточка
  // стоит под крестиком, и вне формы затемнению нечего гасить. Позиционируется
  // для этого только эта страница: экраны с режимом чтения держат описание
  // абсолютом к общему предку, и новая точка привязки сворачивала бы его.
  if (draft && askScrim) {
    view.page.classList.add("nx");
    view.page.append(askScrim);
  }

  // Форма собрана под свой вид, и переключать в ней нечего: полей чужого вида
  // на ней нет вовсе. Обход тут остаётся ради одного живого поля, барьера: он
  // виден только у не агентской приёмки.
  function paint() {
    if (draft) return;
    const bare = newForm.accept === "agent";
    barrierPick.hidden = bare;
    barrierHint.hidden = bare;
    reasonField.hidden = bare;
    view.rankSum.textContent = String(newForm.parts.reduce((a, b) => a + Number(b), 0));
    view.rankNote.textContent = "= " + newForm.parts.join("+");
  }

  // Курсор встаёт в поле наименования: с него человек и начинает, а описание
  // ждёт готовым шаблоном разделов ниже. Ставится он только со свежим
  // шаблоном: перерисовка по фокусу окна не должна выдёргивать курсор из того
  // поля, где человек пишет.
  if (seeded && view.title && view.title.focus) {
    view.title.focus();
    if (view.title.setSelectionRange) view.title.setSelectionRange(0, 0);
  }

  // Escape уводит с формы той же дорогой, что и крестик с кнопкой: руки на
  // клавиатуре, и тянуться к ним ради отказа не надо. Вопрос над набранной
  // формой при этом виден глазами: у задачи он встаёт в кнопку, у черновика
  // карточкой под крестиком.
  newEscape = () => { leaveNew(view.quit); };

  view.touch();
}

// Escape на форме заведения: обработчик один на страницу, а форма подставляет
// в него свою дорогу. Живёт он ровно пока открыт экран заведения: с чужого
// экрана клавиша не должна уводить никуда.
let newEscape = null;

function wireNewKey() {
  document.addEventListener("keydown", (ev) => {
    // Всплывашка гасится той же клавишей, и пока она открыта, Escape её и
    // гасит: уводить с экрана заодно с ней значило бы терять форму на
    // случайном промахе.
    if (ev.key !== "Escape" || popupsOpen.size) return;
    if (!route().make || !newEscape) return;
    if (ev.preventDefault) ev.preventDefault();
    newEscape();
  });
}

// Экран ленты уведомлений по макету DK-216 («05 Лента»): три типа событий DoD
// (стоп работы, зов человека, завершение задачи), фильтры по типам,
// группировка по дням и действие у стопа. События сервер берёт из журнала
// уведомителя ~/.devkit/notify.log, живут они на SSE: стоп, случившийся при
// открытом экране, доезжает без перезагрузки страницы.
const FEED_FILTERS = [
  { kind: "", name: "Все" },
  { kind: "stop", name: "Остановки" },
  { kind: "wait", name: "Ожидание пользователя" },
  { kind: "task", name: "Задачи" },
];
const FEED_ICONS = { stop: "i-stop", wait: "i-wait", task: "i-done" };

// Значок берётся копией из разметки страницы (макет «05 Лента»): фигуры
// событий и колокольчика собирались рамками стилей и читались обрубками, а
// внешних картинок и шрифта значков у статики нет.
function icon(name) {
  const tpl = document.getElementById("icons");
  const node = tpl && tpl.content.querySelector('[data-ico="' + name + '"]');
  return node ? node.cloneNode(true) : el("i");
}
const MONTHS = ["января", "февраля", "марта", "апреля", "мая", "июня",
  "июля", "августа", "сентября", "октября", "ноября", "декабря"];

function isoDay(d) {
  return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") +
    "-" + String(d.getDate()).padStart(2, "0");
}

// Заголовок дня: уведомитель пишет местное время, поэтому сегодня и вчера
// считаются местным же календарём, а не сдвигом в UTC.
function dayLabel(day) {
  const parts = day.split("-");
  if (parts.length !== 3) return day || "без даты";
  const human = Number(parts[2]) + " " + (MONTHS[Number(parts[1]) - 1] || "");
  const now = new Date();
  if (day === isoDay(now)) return "Сегодня, " + human;
  if (day === isoDay(new Date(now.getTime() - 86400000))) return "Вчера, " + human;
  return human + " " + parts[0];
}

function feedItemEl(project, n) {
  const item = el("div", "nitem");
  const kind = FEED_ICONS[n.kind] || "i-other";
  const ico = el("div", "nico " + kind);
  ico.append(icon(kind));
  item.append(ico);
  const b = el("div", "nb2");
  b.append(withFull(el("div", "t1", n.title), n.title));
  if (n.body) b.append(el("div", "t2", n.body));
  // Про недошедший баннер человеку в списке событий сказать нечего: он читает
  // список, а не разбирает канал доставки, и строка «фокус не определился,
  // зовём» была для него служебным шумом. Причина осталась в журнале
  // уведомителя, где её и разбирают (замечание 3 девятого круга POC).
  // Задачу и проект событие несёт своими полями (DK-323), и переход идёт по
  // ним: работа поднимается там, где событие случилось, а не в открытом на
  // экране проекте. Поля у события нет только у старых строк журнала, и тогда
  // проектом остаётся открытый.
  const to = n.project || project;
  if (n.id) {
    // Номер задачи виден прямо в строке события: сервер тянет его из реестра
    // чатов, когда само событие задачу не назвало (замечание 5). Нажатие ведёт
    // на строку доски.
    const tag = el("span", "nid", n.id);
    tag.addEventListener("click", (ev) => {
      ev.stopPropagation();
      goKeepingChat(to + "/" + n.id);
    });
    b.append(tag);
    const acts = el("div", "acts");
    if (n.kind === "stop") {
      const up = el("button", "btn btn-acc", "Поднять виток");
      up.addEventListener("click", () => { startRun(to, n.id).catch(console.error); });
      acts.append(up);
    }
    const open = el("button", "btn", "Открыть " + n.id);
    open.addEventListener("click", () => { goKeepingChat(to + "/" + n.id); });
    const jrn = el("a", "", "Чат агента");
    jrn.href = "#" + taskChatHash(to, n.id);
    acts.append(open, jrn);
    b.append(acts);
  } else {
    // Событие без задачи бывает честно: самопроверка канала, авария контура,
    // строка журнала старше полей. Объяснять это каждой карточкой не надо,
    // отсутствие кнопки говорит само; печатается только спорная привязка,
    // которую сервер назвал словами (под обрезанный ID сессии попали две
    // записи реестра, и выбирать между ними наугад нельзя).
    if (n.note) b.append(el("div", "t2", n.note));
  }
  // Событие про ждущий чат ведёт прямо в него: до этого «ждёт ввода» стояло
  // строкой без выхода, и человек искал чат руками (замечание 19).
  if (n.chat) {
    const acts = el("div", "acts");
    const go = el("button", "btn", "Открыть чат");
    go.addEventListener("click", () => { openChat(chatAddr(to, n.chat)); });
    acts.append(go);
    b.append(acts);
  }
  item.append(b);
  item.append(el("div", "ntime", (n.time || "").slice(11, 16)));
  return item;
}

// Свежие сверху, дни отдельными карточками: так лента читается сверху вниз,
// как её и рисует макет.
function renderFeedItems(box, project, items, note) {
  if (!items.length) {
    say(box, "empty", note || "уведомлений нет");
    return;
  }
  box.replaceChildren();
  let day = "";
  let card = null;
  for (const n of items) {
    const d = (n.time || "").slice(0, 10);
    if (d !== day || !card) {
      day = d;
      card = el("div", "card");
      box.append(el("div", "nday", dayLabel(d)), card);
    }
    card.append(feedItemEl(project, n));
  }
}

// Точка на колокольчике вместо счётчика непрочитанного (решение DK-246):
// отметок прочитанного у сервера нет и не будет, поэтому «новое» считается по
// времени последнего захода на ленту, а держит его сам браузер. Из двух
// честных вариантов это тот, который не врёт числом: точка говорит, что после
// прошлого захода события были, и не притворяется, что знает, сколько их
// человек прочитал.
const FEED_SEEN_KEY = "devkit.feed.seen";

function feedSeen() {
  try {
    return localStorage.getItem(FEED_SEEN_KEY) || "";
  } catch (err) {
    // Приватное окно запрещает хранилище: точка тогда просто не загорается,
    // ломать из-за этого экран не за что.
    return "";
  }
}

function markFeedSeen(time) {
  if (!time || time <= feedSeen()) return;
  try {
    localStorage.setItem(FEED_SEEN_KEY, time);
  } catch (err) {
    return;
  }
  showBellDot(false);
}

function showBellDot(on) {
  document.getElementById("bell-dot").hidden = !on;
}

// Время в журнале уведомителя местное и без зоны, поэтому и заход считается
// местными часами браузера. Дашборд обычно смотрят с той же машины, а на чужой
// с уехавшими часами точка ошибётся в одну сторону: покажет лишнее или
// смолчит до следующего события.
function nowStamp() {
  const d = new Date();
  const p = (v) => String(v).padStart(2, "0");
  return isoDay(d) + "T" + p(d.getHours()) + ":" + p(d.getMinutes()) + ":" +
    p(d.getSeconds());
}

// Колокольчик знает про новое, не открывая ленту: обычный (не потоковый)
// ответ ленты стоит одного чтения журнала, и ходит он тем же кругом, что и
// обновление доски, то есть по фокусу окна и смене экрана.
async function refreshBellDot() {
  const r = await api("/api/notifications");
  const items = (r.body && r.body.items) || [];
  const last = items.length ? items[items.length - 1].time || "" : "";
  const seen = feedSeen();
  // Первый заход в браузере: точка не загорается на всей прошлой истории
  // журнала, отсчёт начинается с этой минуты.
  if (!seen) {
    markFeedSeen(nowStamp());
    return;
  }
  showBellDot(Boolean(last) && last > seen);
}

// Полка ждущих (DK-696): все задачи и разговоры машины, вставшие на вопросе
// человеку, одним местом в шапке. Прежде ждущая строка была видна только чипом
// в Blocked, и после парковки человек искал её глазами среди семи соседей, а
// свёрнутая секция добавляла к дороге ещё один щелчок. Полка стоит вне секции и
// открывается с любого экрана, потому что шапка одна на все.
const WAIT_POLL = 15000;

// Список приезжает машинной ручкой и живёт до следующего захода: полку
// открывают нажатием, и собирать её ответом сети значило бы показывать пустое
// место, пока идёт запрос.
let waitList = { items: [], errors: [] };

async function refreshWaits() {
  const r = await api("/api/waiting");
  const body = (r.ok && r.body) || {};
  waitList = { items: body.items || [], errors: body.errors || [] };
  paintWaitBadge();
  // Открытая полка обновляется на месте: закрывать её под рукой человека
  // значило бы отбирать список ровно тогда, когда он его читает.
  if (waitShelf) fillWaitShelf(waitShelf);
}

// Число ждущих клеймом на кнопке. Кнопка стоит всегда, а не появляется с первым
// вопросом: место, приходящее и уходящее, человек не запоминает, и искать его
// пришлось бы заново каждый раз.
function paintWaitBadge() {
  const btn = document.getElementById("waits");
  if (!btn) return;
  const n = waitList.items.length;
  const dot = document.getElementById("waits-n");
  if (dot) {
    dot.textContent = String(n);
    dot.hidden = !n;
  }
  btn.classList.toggle("wsome", Boolean(n));
  btn.title = n ? n + " " + plural(n, "ждёт", "ждут", "ждут") + " ответа" : "Никто не ждёт ответа";
  btn.setAttribute("aria-label", btn.title);
}

// Слова строки полки: состояние и сколько уже ждут. Отсчёт до срока тут не
// повторяется, его говорит чип самой строки доски; полке важно обратное, как
// давно человек молчит.
function waitAgeWords(w, now) {
  const age = pulseAge(w.since, now);
  return age ? age + " без ответа" : "";
}

let waitShelf = null;
let waitShelfHeld = null;

function waitShelfShut() {
  popupDrop(waitShelfHeld);
  waitShelfHeld = null;
  if (waitShelf) {
    waitShelf.remove();
    waitShelf = null;
  }
}

// Сколько знаков вопроса влезает в строку полки. Ширина полки под четыре сотни
// пикселей, и на этой длине фраза ещё читается целиком, а дальше её всё равно
// режет многоточием сам браузер.
const WAIT_ASK_CUT = 90;

// Вопросы признака без вариантов ответа. Сервер (askLines в waiting.go) кладёт
// в один массив и текст вопроса, и варианты к нему: тот же массив читает блок
// вопроса в разговоре, где варианты человеку подсказка. Вариант узнаётся по
// метке строки, «- » у обычного и «* » у рекомендованного.
function waitAsks(lines) {
  return (lines || [])
    .map((s) => String(s || "").trim())
    .filter((s) => s && !s.startsWith("- ") && !s.startsWith("* "));
}

// Строка полки ведёт в разговор ждущего: адрес выбрал сервер (сессия точнее
// задачи), а проект едет в самом адресе, потому что полка машинная и открывают
// её и с главной, где своего проекта нет вовсе. Парковка это исключение: у неё
// нет ни сессии, ни живого разговора, вопрос лежит в причине блока самой
// строки, и щелчок ведёт туда же, а не в чат, где вопроса нет и быть не может
// (замечание человека по приёмке DK-696, 2026-09-05: DK-565).
function waitRow(it, now) {
  const row = el("div", "wsrow");
  const head = el("div", "wshrow");
  head.append(el("span", "chip c-proj", it.project));
  if (it.id) head.append(el("b", "", it.id));
  const w = it.waiting || {};
  if (it.title) head.append(withFull(el("span", "wstitle", it.title), it.title));
  head.append(el("span", "chip c-wait", w.state || "ждёт ответа"));
  const age = waitAgeWords(w, now);
  if (age) head.append(el("span", "wsage", age));
  row.append(head);
  // Полка это список ждущих, а не чат: в строке стоит одна фраза о том, о чём
  // спрашивают, и счёт остальных вопросов. Варианты ответа сюда не едут вовсе,
  // за ними человек идёт в разговор щелчком по строке. Живой признак несёт
  // два-четыре вопроса с вариантами, и целиком они давали строку в две тысячи
  // знаков: шесть таких подряд читались портянкой чата, а вопроса к себе
  // человек в них не находил (возврат из архива DK-696, 2026-09-07).
  const foot = el("div", "wsfoot");
  const qs = waitAsks(w.questions);
  if (qs.length) {
    foot.append(withFull(el("span", "wsq", foldPeek(qs[0], WAIT_ASK_CUT)), qs.join("\n")));
    if (qs.length > 1) foot.append(el("span", "wsmore", "и ещё " + (qs.length - 1)));
  }
  foot.append(el("span", "wsnote", w.note || "источник не назван"));
  row.append(foot);
  row.addEventListener("click", () => {
    waitShelfShut();
    if (w.source === "parked" && it.id) {
      location.hash = it.project + "/" + it.id;
      return;
    }
    const at = shownProject || route().proj;
    openChat(it.project && it.project !== at ? it.project + CHAT_PROJ_SEP + it.addr : it.addr);
  });
  return row;
}

function fillWaitShelf(box) {
  box.replaceChildren();
  const now = Date.now();
  const head = el("div", "wshead", "Ждут ответа");
  head.append(el("span", "n", String(waitList.items.length)));
  box.append(head);
  const rows = el("div", "wsrows");
  for (const it of waitList.items) rows.append(waitRow(it, now));
  box.append(rows);
  if (!waitList.items.length) rows.append(el("div", "hint", "никто не ждёт ответа"));
  // Отказ доски виден прямо тут: пустая полка при нечитаемой доске это не
  // «никто не ждёт», и молчать об этом значит врать спокойным видом.
  for (const why of waitList.errors) box.append(el("div", "hint", "доска не прочиталась, " + why));
}

function waitShelfOpen(btn, host) {
  const had = waitShelf;
  waitShelfShut();
  // Повторное нажатие по кнопке закрывает полку, а не собирает её заново.
  if (had) return;
  popupsShut(null);
  const box = el("div", "wshelf");
  fillWaitShelf(box);
  (host || btn.parentNode).append(box);
  waitShelf = box;
  waitShelfHeld = popupHold(box, waitShelfShut);
  // Список перечитывается открытием: между заходами опроса вопрос успевает и
  // прийти, и уйти, а человек смотрит на полку ровно затем, чтобы узнать, как
  // дела сейчас.
  refreshWaits().catch(console.error);
}

// Флеш-уведомление в углу окна (макет «05 Лента»): новое событие всплывает
// поверх любого экрана и гаснет само, полоска под текстом показывает остаток
// времени. Крестик и смахивание пальцем убирают карточку на месте, не трогая
// открытый экран, тап по телу ведёт в ленту. Копится не больше трёх,
// последнее сверху; на узком экране видна только верхняя (см.
// `.flash:not(:first-child)` в style.css), три подряд там закрывают собой
// весь рабочий экран.
const FLASH_LIFE = 8000;
const FLASH_MAX = 3;

// Момент подключения к потоку: хвост журнала, который сервер отдаёт сразу,
// всплывать не должен. Флеш это про то, что случилось при открытом окне.
let flashSince = "";

// Смахивание отличают от дрожания пальца при тапе пройденным расстоянием:
// короткий сдвиг остаётся тапом и ведёт в ленту, дальний (48 пикселей,
// заметно больше случайного дрожания) закрывает карточку без перехода.
function flashSwiped(dx) {
  return Math.abs(dx) >= 48;
}

// Карточка поверх экрана: общий каркас всплывающего события ленты и ответа на
// нажатие. Контейнер `.flashes` вынесен из потока документа (`position:fixed`
// в style.css), поэтому ни появление карточки, ни её уход на экране ничего не
// двигают. У двух случаев общий ровно каркас: карточка, крестик, полоска
// остатка времени с таймером и потолок числа карточек; смахивание пальцем и
// переход в ленту остаются событию, ответ на нажатие никуда не ведёт. Жизнь в
// ноль означает карточку без таймера: она ждёт крестика, и так живёт отказ.
function toast(spec) {
  const box = document.getElementById("flashes");
  if (!box) return null;
  const card = el("div", "flash" + (spec.cls ? " " + spec.cls : ""));
  const close = el("button", "nx");
  close.setAttribute("aria-label", "Закрыть");
  close.title = "Закрыть";
  close.append(icon("close"));
  let timer = 0;
  const dismiss = () => {
    clearTimeout(timer);
    card.remove();
  };
  if (spec.life) {
    const bar = el("div", "flife");
    bar.style.animationDuration = spec.life + "ms";
    spec.body.append(bar);
    timer = setTimeout(dismiss, spec.life);
  }
  close.addEventListener("click", (ev) => {
    ev.stopPropagation();
    dismiss();
  });
  card.append(...spec.parts, close);
  box.prepend(card);
  while (box.childElementCount > FLASH_MAX) box.lastElementChild.remove();
  return { card, dismiss };
}

function showFlash(n) {
  const dot = el("span", "pdot " + (n.kind === "task" ? "pd-run" : "pd-warn"));
  const body = el("div", "ft");
  body.append(el("b", "", n.title || "событие ленты"));
  if (n.body) body.append(el("span", "", n.body));
  const shown = toast({
    parts: [dot, body, el("span", "fw", "сейчас")],
    body,
    life: FLASH_LIFE,
  });
  if (!shown) return;
  const { card, dismiss } = shown;
  // Смахивание работает через pointer-события: они покрывают и тач, и мышь
  // одним обработчиком, второй код на touchstart/touchmove не нужен.
  let startX = null;
  let dx = 0;
  card.addEventListener("pointerdown", (ev) => {
    startX = ev.clientX;
    dx = 0;
    card.classList.add("dragging");
    card.setPointerCapture(ev.pointerId);
  });
  card.addEventListener("pointermove", (ev) => {
    if (startX === null) return;
    dx = ev.clientX - startX;
    card.style.transform = "translateX(" + dx + "px)";
    card.style.opacity = String(Math.max(1 - Math.abs(dx) / 260, 0.2));
  });
  const release = () => {
    if (startX === null) return;
    startX = null;
    card.classList.remove("dragging");
    if (flashSwiped(dx)) {
      dismiss();
      return;
    }
    card.style.transform = "";
    card.style.opacity = "";
  };
  card.addEventListener("pointerup", release);
  card.addEventListener("pointercancel", release);
  card.addEventListener("click", () => {
    // Смахивание не должно попутно уводить в ленту: клик проверяет тот же
    // пройденный путь, что и release.
    if (flashSwiped(dx)) return;
    dismiss();
    goKeepingChat((shownProject || route().proj) + "/feed");
  });
}

// Всплывать ли уведомлению: событие старше подключения это хвост журнала,
// который сервер отдаёт сразу, и всплывать ему незачем; на открытой ленте
// событие и так дописывается строкой, второй раз его показывать не надо.
// Какой разговор сейчас открыт в панели: по нему уведомления молчат. Событие
// про диалог, который человек и так читает, всплывать баннером не должно, он
// смотрит прямо на него (замечание 4 шестого круга POC).
let chatShown = { project: "", sid: "", task: "" };

// Уведомление про открытый разговор: своя сессия либо своя задача в том же
// проекте. Про чужую работу баннер остаётся, там человек ничего не видит.
function flashMuted(n) {
  if (!n || !chatShown.project) return false;
  if (n.project && n.project !== chatShown.project) return false;
  if (chatShown.sid && n.session && n.session === chatShown.sid) return true;
  return Boolean(chatShown.task && n.id && n.id === chatShown.task);
}

// Карточка это второй показ уже доставленного баннера: уведомитель сам решает,
// чему быть громким (поле level), и отмечает, дошёл ли баннер до человека
// (поле sent), поэтому карточкой всплывает только доставленное громкое
// событие. Фоновые поводы и повторы, задушенные дросселем, остаются в ленте
// строками: при живом конвейере их набирается до трёх на один законченный
// ход, и столбик одинаковых карточек закрывал собой рабочий экран.
function flashWorthy(n, since, onFeed) {
  return Boolean(n && n.time) && n.time > since && !onFeed && !flashMuted(n)
    && n.sent && n.level === "громкий";
}

// Браузерное уведомление о сроке (DK-1466): напоминание по сроку ложится в
// ленту фоновым уровнем, и системного баннера у него нет, а срок имеет смысл
// и из другого окна. Поэтому свежее событие task_due дублируется уведомлением
// самого браузера, включается оно вручную на экране ленты: запрос разрешения
// со старта страницы браузеры бракуют, и человек сам решает, что дашборд
// может звать его мимо вкладки. Выбор живёт в localStorage тем же порядком,
// что остальные переключатели страницы.
const BELL_DUE_KEY = "bell.due";

function bellDueOn() {
  return localStorage.getItem(BELL_DUE_KEY) === "1";
}

// Показ идёт только на фоне: окно в фокусе уже несёт всплывающую карточку и
// строку ленты, вторая копия у системной панели была бы спамом. Окно другой
// вкладки фокуса не имеет, и уведомление доходит именно туда.
function bellDueShow(n) {
  if (!bellDueOn() || !n || n.reason !== "task_due") return;
  if (document.hasFocus()) return;
  if (!("Notification" in window) || Notification.permission !== "granted") return;
  try {
    const note = new Notification(n.title || "срок строки доски", { body: n.body || "", tag: "task-due" });
    // Тап возвращает на ленту проекта, чей срок прозвенел: адрес тот же, что у
    // карточки, второй маршрут заводить незачем.
    note.addEventListener("click", () => {
      window.focus();
      goKeepingChat((n.project || route().proj) + "/feed");
      note.close();
    });
  } catch (err) {
    // Встроенные окна и просмотрщики без полного Notification падают на
    // конструкторе: уведомление там не состоится, лента остаётся строками.
    console.warn("браузерное уведомление не поднялось", err);
  }
}

// Событие уведомителя это и повод перечитать открытый список задач: статус
// строки двигает агент у себя, и до списка это доезжало только по фокусу окна,
// то есть после ухода из окна и обратно. Постоянного опроса при этом не
// заводится, ход идёт на пришедшее событие своего проекта.
function boardEcho(n) {
  const rt = route();
  if (!rt.proj || rt.id || rt.feed || rt.drafts || rt.make) return;
  if (n && n.project && n.project !== rt.proj) return;
  refresh().catch(console.error);
}

// Поток флеша живёт отдельно от экранов: он не закрывается при переходах,
// иначе уведомление приходило бы только на ленте, где оно и так видно строкой.
function wireFlash() {
  flashSince = nowStamp();
  const es = new EventSource("/api/notifications?stream=1");
  es.onmessage = (ev) => {
    let n;
    try {
      n = JSON.parse(ev.data);
    } catch (err) {
      return;
    }
    // Хвост журнала, который сервер отдаёт при подключении, доску не дёргает:
    // перечитывать её на каждое вчерашнее событие значило бы гонять taskctl
    // пачкой на ровном месте.
    if (Boolean(n && n.time) && n.time > flashSince) {
      boardEcho(n);
      bellDueShow(n);
    }
    if (!Boolean(n && n.time) || n.time <= flashSince) return;
    // Отбор карточки идёт до движения курсора потока: курсор и точка
    // колокольчика идут любым свежим событием, а не только всплывшим, иначе
    // фоновые поводы и повторы, задушенные дросселем, выпадали бы и из
    // колокольчика, оставаясь строками самой ленты.
    const worthy = flashWorthy(n, flashSince, route().feed);
    flashSince = n.time;
    // Точка на колокольчике загорается тем же событием: ждать фокуса окна,
    // чтобы узнать о случившемся при открытом окне, было бы странно.
    showBellDot(n.time > feedSeen());
    if (!worthy) return;
    showFlash(n);
  };
}

function renderFeed(project) {
  // Заход на ленту гасит точку: всё, что было до этой минуты, человек видит
  // прямо сейчас.
  markFeedSeen(nowStamp());
  const groups = document.getElementById("groups");
  groups.replaceChildren();
  // Заголовок не пересказывает состав ленты: что в неё попадает, говорит
  // значок информации по наведению.
  const head = el("div", "nhead");
  head.append(el("h2", "", "Уведомления"));
  const info = el("span", "tipwrap");
  const knob = el("span", "tipq", "i");
  knob.setAttribute("aria-label", "Что попадает в ленту");
  knob.addEventListener("click", () => { info.classList.toggle("on"); });
  info.append(knob, el("div", "tipbox", "На этом экране отображаются все уведомления от агентов"));
  head.append(info);
  // Переключатель браузерных уведомлений о сроке стоит здесь же: экран ленты
  // это то место, где человек видит, какие события приходят, и решает, какие
  // из них должны догонять его мимо вкладки.
  const bell = el("button", "btn btn-sm");
  const bellWord = () => (bellDueOn() ? "срок в браузере: вкл" : "срок в браузере: выкл");
  bell.textContent = bellWord();
  bell.addEventListener("click", async () => {
    if (bellDueOn()) {
      localStorage.setItem(BELL_DUE_KEY, "0");
      bell.textContent = bellWord();
      return;
    }
    if (!("Notification" in window)) {
      bell.textContent = "браузер не умеет уведомления";
      return;
    }
    const verdict = await Notification.requestPermission();
    if (verdict !== "granted") {
      bell.textContent = "браузер запретил уведомления";
      return;
    }
    localStorage.setItem(BELL_DUE_KEY, "1");
    bell.textContent = bellWord();
  });
  head.append(bell);
  const chips = el("div", "filters");
  const list = el("div", "ngroups");
  groups.append(head, chips, list);
  groups.append(el("div", "chan",
    "Лента машинная: в ней события всех досок сразу, а действие у события ведёт в тот проект, " +
    "где оно случилось."));

  let kind = "";
  let items = [];
  const wire = () => {
    // Отбор держит сервер, экран ходит тем же параметром, что и smoke; поток
    // прежнего фильтра закрывается, иначе соединения копились бы на каждом
    // нажатии.
    closeAgentLive();
    items = [];
    say(list, "empty", "лента читается...");
    const es = new EventSource("/api/notifications?stream=1" + (kind ? "&kind=" + kind : ""));
    agentLive.push(() => es.close());
    let pending = 0;
    const redraw = () => {
      if (pending) return;
      pending = setTimeout(() => { pending = 0; renderFeedItems(list, project, items); }, 0);
    };
    es.addEventListener("note", (ev) => {
      items = [];
      renderFeedItems(list, project, items, ev.data);
    });
    es.onmessage = (ev) => {
      let n;
      try {
        n = JSON.parse(ev.data);
      } catch (err) {
        return;
      }
      items.unshift(n);
      // Событие пришло на открытую ленту: оно уже прочитано, и точка на
      // колокольчике по нему не загорается.
      markFeedSeen(n.time);
      redraw();
    };
  };
  for (const f of FEED_FILTERS) {
    const chip = el("span", "fchip" + (f.kind === kind ? " on" : ""), f.name);
    chip.addEventListener("click", () => {
      kind = f.kind;
      for (const c of chips.children) c.classList.remove("on");
      chip.classList.add("on");
      wire();
    });
    chips.append(chip);
  }
  wire();
}

// Главная это список проектов, и на неё уводит кнопка «На главную» с любого
// экрана. На ноутбуке проекты стоят и в боковой колонке, на телефоне колонки
// нет, а барабан выбора виден только на доске, поэтому свой экран у списка
// нужен обоим форм-факторам.
// Легенда кружков: на ноутбуке всплывает по знаку у заголовка, на телефоне
// наведения нет, и тот же знак разворачивает её нажатием.
const DOT_LEGEND = [
  ["", "нет активных задач"],
  ["pd-run", "идёт работа агентов"],
  ["pd-warn", "требуется внимание, задача приостановлена или ожидает пользователя"],
];

function dotLegend() {
  const wrap = el("span", "tipwrap");
  const knob = el("span", "tipq", "?");
  knob.setAttribute("aria-label", "Статусы индикатора");
  const box = el("div", "tipbox");
  box.append(el("b", "", "Статусы индикатора"));
  for (const [cls, why] of DOT_LEGEND) {
    const line = el("div", "tipl");
    line.append(el("span", "pdot" + (cls ? " " + cls : "")), document.createTextNode(why));
    box.append(line);
  }
  knob.addEventListener("click", () => { wrap.classList.toggle("on"); });
  wrap.append(knob, box);
  return wrap;
}

// Причина словами рядом с кружком: что именно идёт и почему проект ждёт
// человека. У тихого проекта её нет.
function projectWhy(p) {
  const works = p.works || [];
  if (works.length) {
    const ids = works.map((w) => w.id || "интерактивная сессия").join(", ");
    return works.length + " " + plural(works.length, "задача", "задачи", "задач") +
      " в работе: " + ids;
  }
  const check = (p.sections && p.sections.check) || 0;
  if (check) {
    return "ждёт проверки: " + check + " " +
      plural(check, "задача", "задачи", "задач") + " в Check";
  }
  return "";
}

// Плюс у карточки проекта: заведение принадлежит проекту, и на общей странице
// ему место у самой карточки, а не полосой кнопок внизу. Полоса называла один
// проект из списка, и завести задачу в соседний с главной было нечем
// (замечание пользователя). Дорог за плюсом две, задача и черновик, поэтому он
// открывает меню, а не ведёт сразу.
let homeMenu = null;
let homeMenuHeld = null;

function homeMenuShut() {
  popupDrop(homeMenuHeld);
  homeMenuHeld = null;
  if (homeMenu) {
    homeMenu.remove();
    homeMenu = null;
  }
}

// Меню заведения: два пункта, черновик и задача, и выбор ведёт сразу в свою
// форму. Стоит оно у кнопки заведения везде, где та есть: у плюса карточки на
// главной и у кнопки на доске. Промежуточного экрана выбора тут нет: он стоил
// человеку лишнего перехода там, где хватает выпадашки (решение пользователя).
// Закрывается меню теми же тремя путями, что остальные всплывашки дашборда:
// повторным нажатием, кликом мимо и Escape.
// host это узел, внутри которого ляжет меню: по умолчанию сосед кнопки, а
// кнопке шапки меню кладётся в неё саму, потому что место всплывашке задаёт
// ближайший предок с position, и у ряда значков шапки такого предка нет.
function makeMenuAt(btn, project, host) {
  const had = homeMenu;
  homeMenuShut();
  // Повторное нажатие по той же кнопке закрывает меню, а не собирает его
  // заново под пальцем.
  if (had && had.dataset.project === project) return;
  // Соседняя всплывашка уходит с открытием этой: два раскрытых списка разом
  // экран не показывает ни в одном месте дашборда.
  popupsShut(null);
  const menu = el("div", "pmenu");
  menu.dataset.project = project;
  for (const [label, draft] of [["Черновик", true], ["Задача", false]]) {
    const opt = el("div", "pmrow", label);
    opt.addEventListener("click", (e) => {
      e.stopPropagation();
      homeMenuShut();
      newForm.draft = draft;
      goKeepingChat(project + "/new/" + (draft ? "draft" : "task"));
    });
    menu.append(opt);
  }
  // Третий пункт заводит не строку, а связь между готовыми: цепочка ставит
  // рёбра со взводом на строки, которые на доске уже есть. Стоит он тут же,
  // потому что спрашивают об этом там же, где о заведении, глядя на список
  // доски (DK-942).
  const chain = el("div", "pmrow", "Цепочка");
  chain.addEventListener("click", (e) => {
    e.stopPropagation();
    homeMenuShut();
    chainOpen(project, []);
  });
  menu.append(chain);
  (host || btn.parentNode).append(menu);
  homeMenu = menu;
  homeMenuHeld = popupHold(menu, homeMenuShut);
}

function makePlus(project) {
  const btn = el("button", "pplus", "+");
  btn.type = "button";
  btn.title = "Завести в " + project;
  btn.setAttribute("aria-label", "Завести в " + project);
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    makeMenuAt(btn, project);
  });
  return btn;
}

// Главная это обзор поверх досок (DK-1465). Прежде она была списком проектов
// с карточкой квоты, и вопрос «что сейчас горит» собирался по вкладкам:
// просроченное ищется на доске каждого проекта, ждущие держатся в полке
// шапки, сделанное сверяется с архивом. Обзор собирает всё это одной
// машинной ручкой, как полка ждущих: у главной своего проекта нет.
let overviewData = null;

async function refreshOverview() {
  const r = await api("/api/overview");
  if (r.ok) {
    overviewData = r.body;
    return;
  }
  // Отказ обзора не оставляет виджеты молчанием: причина стоит на их месте
  // словами, потому что пустые списки при сломанном обходе читались бы как
  // «всё в порядке».
  overviewData = { errors: [apiSaid(r)] };
}

// Шапка виджета: название и счётчик. Счётчик стоит и при нуле, а не
// появляется с первой строкой: место, приходящее и уходящее, глаз не держит.
function ovHead(w, title, n) {
  const head = el("div", "ovwh");
  head.append(el("h3", "", title));
  head.append(el("span", "n", String(n)));
  w.append(head);
}

// Общий каркас виджета: шапка со счётчиком, строки и слова на пустоте. Пустота
// называется словами, молчащий виджет неотличим от не съехавшего ответа.
// rowOf рисует строку, своя у ждущих, целей и записей накопителя.
function ovWidget(title, items, emptySay, rowOf) {
  const w = el("section", "ovw");
  ovHead(w, title, items.length);
  const rows = el("div", "ovrows");
  if (!items.length) {
    rows.append(el("div", "hint", emptySay));
  } else {
    for (const it of items) rows.append(rowOf ? rowOf(it) : ovRow(it));
  }
  w.append(rows);
  return w;
}

// Строка обзора с дороги на экран задачи своего проекта: обзор отвечает на
// вопрос «заглянуть или пройти мимо», и щелчок по строке этот взгляд и делает.
function ovRow(item) {
  const row = el("div", "ovr");
  row.append(el("span", "chip c-proj", item.project));
  row.append(el("b", "", item.id));
  if (item.title) row.append(withFull(el("span", "ovt", item.title), item.title));
  const sect = SECT_WORD[item.sect];
  if (sect) row.append(el("span", "chip c-run", sect));
  const due = dueChip(item);
  if (due) row.append(due);
  // Дожим контроля (DK-1470): у горящей строки с просроченным контролем кнопка
  // стоит в самой строке, дорога на экран задачи не обязательна. Клик по кнопке
  // не открывает задачу: нажатие и ответ на него это один жест.
  if (controlOverdue(item)) {
    const press = el("button", "chip clicky c-block", "дожать");
    press.type = "button";
    press.setAttribute("aria-label", "дожать контроль " + item.id);
    withTip(press, "Поднять инспектора контроля: риски срыва черновиком, " +
      "исполнителю напоминание");
    press.addEventListener("click", (ev) => {
      ev.stopPropagation();
      pressTask(item.project, item.id).catch(console.error);
    });
    row.append(press);
  }
  if (item.r) row.append(el("span", "chip", "R" + item.r));
  row.addEventListener("click", () => { goKeepingChat(item.project + "/" + item.id); });
  return row;
}

// Виджет целей: строка с прогрессом состава. Прогресс это доля закрытых задач
// цели тем же счётом, что кольцо разговора, и словами он здесь: главная
// отвечает «как продвигается», а не рисует второе кольцо.
function ovGoalRow(g) {
  const row = el("div", "ovr");
  row.append(el("span", "chip c-proj", g.project));
  row.append(el("b", "", g.id));
  const title = g.title.replace(/^Цель:\s*/, "");
  if (title) row.append(withFull(el("span", "ovt", title), title));
  const done = g.closed || 0;
  const total = g.total || 0;
  const bar = el("span", "ovbar");
  const fill = el("i", "ovfill");
  if (total) fill.style.width = Math.round((done / total) * 100) + "%";
  bar.append(fill);
  row.append(bar, el("span", "ovnum", done + "/" + total + " " +
    plural(total, "задача", "задачи", "задач")));
  row.addEventListener("click", () => { goKeepingChat(g.project + "/" + g.id); });
  return row;
}

// Виджет ждущих собирается из уже опрошенной полки: главная и шапка держат
// один список, и второй опрос гонял бы те же доски ещё раз. Порядок полки
// (дольше всех ждущий первым) здесь тот же: вопрос «кому отвечать сейчас»
// виджету и шапке задают одинаковый.
const OV_WAIT_LIMIT = 5;

function ovWaitWidget() {
  const all = waitList.items || [];
  const items = all.slice(0, OV_WAIT_LIMIT);
  const now = Date.now();
  const w = ovWidget("Ждут ответа", items, "никто не ждёт ответа", (it) => waitRow(it, now));
  const rows = w.querySelector(".ovrows");
  if (all.length > OV_WAIT_LIMIT) {
    rows.append(el("div", "hint", "и ещё " + (all.length - OV_WAIT_LIMIT) +
      ", вся полка у часов в шапке"));
  }
  for (const why of waitList.errors || []) {
    rows.append(el("div", "hint", "доска не прочиталась, " + why));
  }
  return w;
}

// Каркас обзора: сетка виджетов. Сегодня и просроченное идут первым блоком,
// потому что главная отвечает на вопрос «что горит»; дальше вершина очереди,
// ждущие, вехи, цели, новое накопителя и сделанное за неделю.
function ovGrid(ov) {
  const grid = el("div", "ovgrid");
  // Просроченное и сегодня один виджет: это один вопрос «что горит», и деля
  // его на два, экран заставлял бы сопоставлять два счётчика.
  const burning = [].concat(ov.overdue || [], ov.today || []);
  grid.append(ovWidget("Сегодня и просроченное", burning, "просроченного и сегодняшнего нет"));

  grid.append(ovWidget("Верх по рангу", ov.top || [], "очередь пуста"));

  grid.append(ovWaitWidget());

  grid.append(ovWidget("Ближайшие вехи", ov.milestones || [], "сроков впереди нет"));

  grid.append(ovWidget("Цели в работе", ov.goals || [], "целей в работе нет", ovGoalRow));

  grid.append(ovWidget("Новое без разбора", ov.drafts || [], "накопитель пуст", (d) => {
    const row = el("div", "ovr");
    row.append(el("span", "chip c-proj", d.project));
    row.append(el("b", "", d.id));
    if (d.title) row.append(withFull(el("span", "ovt", d.title), d.title));
    if (d.moved) row.append(el("span", "chip", d.moved.slice(8, 10) + "." + d.moved.slice(5, 7)));
    row.addEventListener("click", () => { goKeepingChat(d.project + "/draft/" + d.id); });
    return row;
  }));

  grid.append(ovWidget("Сделанное за неделю", ov.done || [], "за неделю закрытого нет", (d) => {
    const row = el("div", "ovr");
    row.append(el("span", "chip c-proj", d.project));
    row.append(el("b", "", d.id));
    if (d.title) row.append(withFull(el("span", "ovt", d.title), d.title));
    row.append(el("span", "chip c-run", "закрыто " + d.closed.slice(8, 10) + "." + d.closed.slice(5, 7)));
    return row;
  }));

  for (const why of ov.errors || []) grid.append(el("div", "hint", "обзор не собрался: " + why));
  return grid;
}

// Набранная мысль быстрой записи живёт в localStorage, как черновик реплики:
// главная перерисовывается на каждом возврате к вкладке, и поле, собранное
// заново, очищалось вместе с ней, а обновление страницы уносило мысль целиком
// (находка 1 DK-1503). Удачная запись стирает и память.
const QUICK_DRAFT_KEY = "devkit.quick.draft";

function quickDraftRead() {
  try {
    return localStorage.getItem(QUICK_DRAFT_KEY) || "";
  } catch (err) {
    return "";
  }
}

function quickDraftWrite(text) {
  try {
    if (text) localStorage.setItem(QUICK_DRAFT_KEY, text);
    else localStorage.removeItem(QUICK_DRAFT_KEY);
  } catch (err) {
    // приватный режим браузера: мысль живёт до перезагрузки
  }
}

// Форма быстрой записи: выбор проекта, один текст и две кнопки. «В накопитель»
// кладёт мысль как есть, «с разбором сразу» кладёт и поднимает груминг тем же
// заказом, что кнопка «Грумить» экрана записи. Заголовок собирает сервер из
// первого абзаца (развилка «заголовок-записи»), и поля заголовка с порогом
// здесь нет вовсе: с телефона мысль приходит одним куском, и порог первой
// строки терял запись целиком (DK-447, кейс 10 DK-1198).
function quickCard(projects) {
  const card = el("div", "card quickcard");
  card.append(el("div", "chead", "Быстрая запись"));
  const pick = el("select", "qpick");
  pick.setAttribute("aria-label", "Проект записи");
  for (const p of projects) {
    const opt = el("option", "", p.name);
    opt.value = p.name;
    pick.append(opt);
  }
  // Выбор живёт дольше экрана: следующая мысль чаще всего идёт в тот же
  // проект, и тот же принцип держит выбор доски на главной (lastProject).
  const kept = projects.find((p) => p.name === lastProject());
  if (kept) pick.value = kept.name;
  const text = el("textarea", "qtext");
  text.placeholder = "Мысль одним абзацем: первой фразой станет заголовок, остальное телом";
  text.setAttribute("aria-label", "Текст быстрой записи");
  // Мысль возвращается в поле сама, откуда бы экран ни собрался заново.
  text.value = quickDraftRead();
  text.addEventListener("input", () => { quickDraftWrite(text.value); });
  const bar = el("div", "abar");
  const save = el("button", "btn", "Записать в накопитель");
  save.type = "button";
  const groom = el("button", "btn btn-acc", "Записать с разбором");
  groom.type = "button";
  bar.append(save, groom);
  card.append(pick, text, bar);

  // Обе кнопки ходят одной ручкой и расходятся дорогой после неё, как кнопки
  // формы заведения: запись обязана лечь в накопитель в обоих случаях, а
  // разбор это продолжение, а не второй путь записи.
  const put = async () => {
    const value = text.value.trim();
    if (!value) {
      sayResult("поле обязательно для заполнения", true);
      text.focus();
      return null;
    }
    save.disabled = true;
    groom.disabled = true;
    sayResult("запись черновика...");
    try {
      const r = await api("/api/projects/" + encodeURIComponent(pick.value) + "/drafts",
        { method: "POST", body: { text: value } });
      sayResult(apiSaid(r), !r.ok);
      if (!r.ok) return null;
      text.value = "";
      quickDraftWrite("");
      return r.body || {};
    } finally {
      save.disabled = false;
      groom.disabled = false;
    }
  };
  save.addEventListener("click", () => {
    put().then((done) => {
      if (done && done.id) freshRow = done.id;
      if (done) refresh().catch(console.error);
    }).catch(console.error);
  });
  groom.addEventListener("click", () => {
    put().then(async (done) => {
      if (!done || !done.id) return;
      await groomDraft(pick.value, done.id, pick.value + "/draft/" + done.id);
    }).catch(console.error);
  });
  return card;
}

async function renderHome(projects) {
  homeMenuShut();
  const groups = document.getElementById("groups");
  // Фокус поля записи помечается до сборки: снятый с дерева узел теряет его, и
  // после сборки возвращать было бы нечего. Возврат фокуса держит набор
  // непрерывным сквозь перерисовку, какую бы она ни пришла.
  const wasTyping = document.activeElement && document.activeElement.classList &&
    document.activeElement.classList.contains("qtext");
  // Своя раскладка главной держится классом колонки: карточки главной несут
  // вертикальные отступы, прочие экраны раскладываются своими правилами
  // (находка 3 DK-1503).
  groups.className = "groups home";
  groups.replaceChildren();
  // Легенда стоит у заголовка шапки, а не отдельной строкой списка: заголовок
  // экрана шапка и рисует.
  document.getElementById("hlegend").replaceChildren(dotLegend());
  // Форма записи стоит первой: главную открывают с телефона мыслью в голове,
  // и прокрутка до формы стоила бы записи дороже, чем обзору его место.
  if (projects.length) {
    groups.append(quickCard(projects));
    if (wasTyping) {
      const field = groups.querySelector(".qtext");
      if (field) field.focus();
    }
  }
  // Обзор догружается вторым кадром: первый показ главной не стоит обхода всех
  // досок. Прежний ответ живёт в памяти страницы, и возврат на главную рисует
  // его сразу, а не заглушку на время нового сбора (находка 2 DK-1503).
  // Заглушка на самый первый заход честна словами: виджеты с пустыми списками
  // читались бы как «очередь пуста» и «сроков нет», пока сбор идёт.
  const ovCard = el("div", "card ovcard");
  ovCard.append(overviewData ? ovGrid(overviewData)
    : el("div", "hint", "обзор собирается"));
  groups.append(ovCard);
  refreshOverview().then(() => {
    // Ответ мог прийти после ухода с главной: отцеплённую карточку он не
    // трогает, следующая сборка главной нарисует его сама.
    if (!ovCard.parentNode) return;
    ovCard.replaceChildren(ovGrid(overviewData || { errors: ["обзор не собрался"] }));
  }).catch(console.error);
  const card = el("div", "card");
  if (!projects.length) card.append(el("div", "empty", "Проектов нет."));
  for (const p of projects) {
    const row = el("div", "prow");
    const st = projectState(p);
    row.append(el("span", "pdot" + (st.cls ? " " + st.cls : "")));
    row.append(el("b", "", p.name));
    const total = Object.values(p.sections || {}).reduce((a, b) => a + b, 0);
    if (p.prefix) {
      row.append(el("span", "chip", p.prefix + ", " + total + " " +
        plural(total, "задача", "задачи", "задач")));
    }
    const why = projectWhy(p);
    if (p.stale) row.append(el("span", "stale", p.stale));
    if (why) row.append(el("span", "stale", why));
    row.append(makePlus(p.name));
    row.addEventListener("click", () => { goKeepingChat(p.name); });
    card.append(row);
  }
  groups.append(card);
  const quota = el("div", "card qcard squota");
  quota.id = "quota-card";
  groups.append(quota);
  // Ресурсы стоят рядом с квотной карточкой: колонки на узком экране нет, а
  // спрос на «что с машиной» с телефона тот же.
  const resCard = el("div", "card rescard squota");
  resCard.id = "res-card";
  groups.append(resCard);
  paintQuota();
  paintResources();
}

// Экран «Агенты» (макет «08 Агенты»): живые работы всех проектов одним
// списком. Своей ручки у экрана нет: works приходят в ответе /api/projects
// вместе со списком проектов, и второго похода на сервер экран не стоит.
// Вид работы словами: чипы отвечают, кто её ведёт и чем она видна. Цель
// названа целью и в интерактивном окне, потому что переписка открыта ровно у
// неё.
// Чипы строки сессии: только то, чего не говорит ничто другое в той же
// строке. Прежде их было шесть, и разбор с человеком снёс пять: проект
// повторял таб доски, «агент цели» повторял название работы, «интерактивная
// сессия» не значила ничего (headless-заходов в списке и так не видно),
// «разговор о задаче» ушёл словом к номеру задачи, а состояние несут кружок и
// давность. Осталось то, ради чего на таб и заходят: чем работа идёт
// (подписка и модель) и почему у неё нет кнопки закрытия.
function workChips(w) {
  const chips = [];
  // Внешняя сессия это единственный намёк на то, почему у строки нет кнопки:
  // слова тут те же, что в хвосте строки, чтобы одно и то же не объяснялось
  // двумя разными способами (решение пользователя).
  if (!agentOwn(w)) {
    chips.push(withTip(el("span", "chip", "внешняя"), WORK_FOREIGN_TIP));
  }
  // Чем работа идёт: подписка и модель. Ради этого на таб и заходят, когда на
  // машине две подписки: работа на glm и работа на подписке по умолчанию
  // выглядели одинаково, а платятся разной квотой (замечание пользователя).
  // Подписка стоит только там, где она известна честно: у окна, поднятого мимо
  // дашборда в чужом доме, её взять неоткуда, и тогда остаётся одна модель.
  if (w.harness) {
    chips.push(withTip(el("span", "chip", w.harness),
      "подписка, чьей квотой платится работа: узнана по дому её журнала"));
  }
  if (w.model) {
    chips.push(withTip(el("span", "chip", w.model),
      w.harness ? "модель работы на подписке " + w.harness : "модель работы"));
  }
  return chips;
}

// Род работы словом у номера задачи: разговор о задаче её не ведёт, строка на
// доске от него своей не становится. Прежде это был чип, и он читался плохо: у
// ведущей работы парного чипа не было вовсе, и разница висела в воздухе
// (разбор пользователя).
function workKindWord(w) {
  return w && w.talk ? "разговор" : "";
}

// Подпись под заголовком: ID, статус со строки доски, чем работа видна и имя
// сессии, по которому её находят в tmux. У работы, чьей строки на доске нет,
// статуса в подписи тоже нет: взять его неоткуда.
function workSub(w) {
  const parts = [];
  if (SECT_WORD[w.sect]) parts.push(SECT_WORD[w.sect]);
  if (w.via === "registry") parts.push("сессии дашборда нет");
  if (w.note) parts.push(w.note);
  // Имя сессии называется там, где она есть: у работы из реестра дашборд
  // сессии не видит, и выдуманное task-BB-7 отправило бы искать её в tmux.
  const name = w.via === "session" ? w.session : (w.via === "tmux" && w.id ? w.kind + "-" + w.id : "");
  if (name) parts.push("сессия " + name);
  return parts.join(", ");
}

function workAge(started, now) {
  if (!started) return "";
  const mins = Math.floor((now / 1000 - started) / 60);
  if (mins < 1) return "меньше минуты";
  if (mins < 60) return mins + " мин";
  return Math.floor(mins / 60) + " ч " + (mins % 60) + " мин";
}

function goButton(label, hash) {
  const btn = el("button", "btn btn-sm", label);
  btn.addEventListener("click", () => { goKeepingChat(hash); });
  return btn;
}

// Куда ведёт разговор строки агентов: у сессии, которую дашборд видит, это её
// собственный чат, а у работы без сессии остаётся адрес задачи, и панель
// поднимет разговор о ней. Панель встаёт хвостом поверх раздела, доска под ней
// не меняется.
function workChatAddr(w) {
  return w.session || w.id || "";
}

// Номер задачи в подписи это ссылка на её форму: из списка агентов человек
// уходит либо в разговор, либо в саму задачу, и обе дороги нужны у каждой
// строки (замечание пользователя). Кликом по строке открывается чат, поэтому
// ссылка гасит всплытие.
function workTaskLink(project, id) {
  const link = el("button", "alink", id);
  link.type = "button";
  link.title = "Открыть задачу " + id;
  link.addEventListener("click", (ev) => {
    ev.stopPropagation();
    goKeepingChat(project + "/" + id);
  });
  return link;
}

// Состояние работы словами и видом кружка. Зелёным горит только идущий ход:
// прежде зелёным была всякая живая сессия, и три десятка окон, молчавших
// часами, выглядели работающими (замечание пользователя по снимку). Само
// состояние считает сервер (workState в board.go), тут оно только называется:
// разъехавшись, кружок и слова мерили бы работу по-разному.
const WORK_LIVE = {
  busy: { word: LIVE_WORD.busy, chip: "c-run", dot: "pulse" },
  waiting: { word: LIVE_WORD.waiting, chip: "c-wait", dot: "dot-wait" },
  idle: { word: LIVE_WORD.idle, chip: "", dot: "dot-idle" },
  dead: { word: LIVE_WORD.dead, chip: "", dot: "dot-other" },
};

// Работа без состояния: сервер его не назвал (старая сборка, поломка разбора),
// и назвать за него нечем. Неизвестность это не работа: прежде такая строка
// горела зелёным кружком, потому что зелёный был умолчанием, и снимать её
// предлагалось наравне с живой (замечание пользователя). Своих слов у
// неизвестности нет ни одного лишнего: серый кружок и честная подпись.
const WORK_UNKNOWN = { word: "состояние неизвестно", chip: "", dot: "dot-other" };

function workKnown(w) {
  return Boolean(w && WORK_LIVE[w.live]);
}

function workLive(w) {
  if (!w) return null;
  return WORK_LIVE[w.live] || WORK_UNKNOWN;
}

// Давность последнего хода словами: по ней видно, живая работа или молчащая.
// Времени может не быть вовсе (реестр без поля времени), и тогда экран молчит,
// а не показывает эпоху.
function workMoved(w, now) {
  return w && w.moved ? pulseAge(w.moved, now) : "";
}

// День последней содержательной реплики и её время. Метка приезжает секундами
// unix, а колонка активности говорит днём: точное время уходит в подсказку,
// потому что в колонке шириной в сотню точек его не показать.
function workMovedDay(moved) {
  const at = new Date(Number(moved) * 1000);
  if (!moved || isNaN(at.getTime())) return "";
  const two = (n) => String(n).padStart(2, "0");
  return at.getFullYear() + "-" + two(at.getMonth() + 1) + "-" + two(at.getDate());
}

function workMovedTime(moved) {
  const at = new Date(Number(moved) * 1000);
  if (!moved || isNaN(at.getTime())) return "";
  return workMovedDay(moved) + " " + at.toLocaleTimeString([],
    { hour: "2-digit", minute: "2-digit" });
}

// Давность работы словами и подсказкой. У разговора с репликами это возраст
// последнего хода, а у разговора, где содержательных реплик не нашлось вовсе,
// честное «реплик нет» со временем начала в подсказке. Сервер считает этот
// возраст по последней реплике человека или агента, а не по времени правки
// файла: транскрипт трогают и при мёртвом содержимом, и брошенный трое суток
// назад разговор стоял простаивающим минуту (разбор пользователя).
function workSaid(w, now) {
  const age = workMoved(w, now);
  if (w && w.silent) {
    return {
      tail: ", реплик нет",
      tip: age
        ? "содержательных реплик в транскрипте нет, разговор заведён " + age + " назад"
        : "содержательных реплик в транскрипте нет, и времени начала разговора тоже не видно",
    };
  }
  return {
    tail: age ? " " + age : "",
    tip: age ? "последний ход " + age + " назад" : "времени последнего хода не видно",
  };
}

function workLiveChip(w, now) {
  const said = workLive(w);
  if (!said) return null;
  if (said === WORK_UNKNOWN) {
    return withTip(el("span", "chip", said.word),
      "сервер не назвал состояния этой работы: ни «активна», ни «простаивает» тут не " +
      "обещано, и снятие ей поэтому не предлагается");
  }
  const age = workSaid(w, now);
  const text = said.word + (said.word === LIVE_WORD.busy ? "" : age.tail);
  const chip = el("span", "chip" + (said.chip ? " " + said.chip : ""), text);
  return withTip(chip, said.word + ": " + age.tip);
}

// Снятие сессии: живой ход это не повод держать окно вечно, и закрыть его надо
// оттуда, где оно видно. Механика та же, что у снятия под перезапуск при смене
// модели (drop) и у стопа конвейера, второй тут не заводится.
async function closeSession(project, w) {
  if (w.session) {
    const r = await api(chatsURL(w.project || project) + "/" + encodeURIComponent(w.session) + "/stop",
      { method: "POST", body: { drop: true } });
    sayResult(r.body.message || r.body.error || "", !r.ok);
    if (r.ok) {
      // Строка уходит из списка тем же ходом, а не следующим обходом экрана:
      // сюда приходят разгребать живые работы, и снятая, оставшаяся стоять,
      // читается как несработавшее нажатие (замечание пользователя, у него
      // tmux-сессий стало меньше, а строка осталась).
      dropSessionRow(w);
      await refresh();
    }
    return r.ok;
  }
  if (w.id) {
    // У работы из tmux своего id сессии в ответе нет: его заполняет только
    // транскрипт (Work.Session в board.go). Снимается такая сессия ручкой
    // работы, а имя ей сервер собирает из вида и номера, task-DK-1.
    const ok = await stopRun(project, w.id);
    if (ok) dropSessionRow(w);
    return ok;
  }
  return false;
}

// Машинное имя состояния «сессии не видно»: сервер называет им работу, чьей
// tmux-сессии на машине нет.
const WORK_DEAD = "dead";

// Сколько после нажатия работа держится в табе, даже если сессии ещё не видно.
// Между нажатием и первым ходом клиента проходят секунды, и всё это время
// строка обязана стоять: пропавшая читалась бы как несработавшее нажатие.
const SESS_LIFT_GRACE = 2 * 60 * 1000;

// Таб сессий показывает живые работы. Разговор, чьей tmux-сессии не видно,
// уходит из таба независимо от того, как она кончилась: снял ли её дашборд,
// убил ли её человек снаружи, вышел ли клиент сам. Прежде уходили только
// снятые из дашборда (память sessGone), а умершие сами висели строками «сессии
// нет 7 мин» с припиской «снимать нечем», и сделать с ними было нечего
// (снимок пользователя). Из общего списка чатов такой разговор никуда не
// девается и открывается резюмом, как и раньше.
//
// Цикл цели из реестра тут не мёртв: его сессию дашборд не видит вовсе, а сам
// цикл идёт (via registry), и прятать его строку значило бы врать о работе
// машины. Только что поднятая работа держится льготным окном: она ещё не жива,
// но и не мертва.
function workShownLive(project, w) {
  if (!w) return false;
  if (w.via !== "session" || w.live !== WORK_DEAD) return true;
  if (!w.id) return false;
  const age = chatLiftAge(project, CHAT_NEW + ":" + w.id);
  return age >= 0 && age < SESS_LIFT_GRACE;
}

function sessionsShown(project, works) {
  return (works || []).filter((w) => workShownLive(project, w));
}

// Снятые сессии и время их снятия. Сервер узнаёт о снятии не мгновенно: он
// смотрит список tmux, а тот успевает ответить по-старому, и строка возвращалась
// следующим же обходом (замечание пользователя: tmux-сессий стало меньше, а
// строка осталась). Память короткая: она держит строку снятой, пока сервер не
// договорит своё, и сама рассасывается.
const sessGone = new Map();
const SESS_GONE_LIVE = 60 * 1000;

function sessGoneMark(w) {
  sessGone.set(workKey(w), Date.now());
}

function sessGoneHides(w) {
  const born = sessGone.get(workKey(w));
  if (!born) return false;
  if (Date.now() - born > SESS_GONE_LIVE) {
    sessGone.delete(workKey(w));
    return false;
  }
  return true;
}

// Снятая строка уходит с экрана сразу: узел находится по тому же ключу, каким
// его кладёт перерисовка списка, а память снятых держит её убранной, пока
// сервер не перестанет её отдавать.
function dropSessionRow(w) {
  sessGoneMark(w);
  const card = findKey(document.getElementById("groups"), "sess-card");
  const node = card && findKey(card, workKey(w));
  if (node && node.remove) node.remove();
}

// Кнопка закрытия с подтверждением для работающей сессии: снять идущий ход
// молча нельзя, а простаивающую держать вторым нажатием незачем (решение
// пользователя). Подтверждение живёт в самой кнопке: карточка поверх строки
// увела бы список из-под пальца.
function closeSessionBtn(project, w) {
  // Закрытие идёт значком, а не словом: в хвосте строки рядом со «Стопом» и
  // чатом слово «Закрыть» съедало колонку действий, а крестик читается сам.
  // Подтверждение слову с крестика не уходит: кнопка вооружается тем же вторым
  // нажатием, а сказано об этом подсказкой и подписью для чтения с экрана.
  const btn = el("button", "btn btn-sm btn-danger btn-ico sclose");
  btn.append(icon("close"));
  btn.setAttribute("aria-label", "Закрыть сессию");
  // Закрывать нечем: имени tmux-сессии у работы нет, и кнопка стоит
  // погашенной. Сам факт «действия нет» это и есть объяснение, разбор в
  // подсказке.
  if (!workDrops(w)) {
    btn.disabled = true;
    return withTip(btn, WORK_FOREIGN_TIP);
  }
  const busy = w.live === "busy" || w.live === "waiting";
  // Работа из списка tmux приходит и без состояния (его называет транскрипт, а
  // у конвейерной сессии его нет): такая держится вторым нажатием наравне с
  // занятой, потому что снятое обратно не поднимается.
  const known = workKnown(w);
  withTip(btn, busy || !known
    ? "Сессия занята: нажмите второй раз, чтобы снять её вместе с идущим ходом"
    : "Снять tmux-сессию: разговор останется в транскрипте, продолжить его можно резюмом");
  let armed = !busy && known;
  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (!armed) {
      armed = true;
      // Взведённая кнопка видна собой: крестик наливается цветом отказа, и
      // вопрос стоит в подсказке с подписью для чтения с экрана. Текстом его
      // тут больше не написать, кнопка со значком места под фразу не держит.
      btn.classList.add("armed");
      // Снятие сессии это не потеря разговора, и сказать это надо ровно тут:
      // человек жмёт вторую кнопку, решая, не потеряет ли он написанное.
      withTip(btn, "Точно закрыть? Снимется только сессия. Разговор останется " +
        "в общем списке чатов и продолжится резюмом.");
      btn.setAttribute("aria-label", "Точно закрыть сессию");
      return;
    }
    btn.disabled = true;
    closeSession(project, w).catch(console.error).finally(() => { btn.disabled = false; });
  });
  return btn;
}

function agentRow(project, w, now) {
  const row = el("tr", "arow");
  const addr = workChatAddr(w);
  const tips = [];
  // Нажатие по строке ведёт туда же, куда ведёт строка доски: на экран задачи,
  // за которой идёт работа. Прежде оно открывало чат, и кнопка чата в той же
  // строке делала ровно это же, а до самой задачи со списка сессий было не
  // добраться иначе как ссылкой на номер (замечание пользователя). У работы без
  // задачи (разговор без строки) своего экрана нет, и там нажатие остаётся
  // входом в разговор.
  const go = w.id
    ? () => { goKeepingChat(project + "/" + w.id); }
    : (addr ? () => { openChat(chatAddr(project, addr)); } : null);
  if (w.id) tips.push("Открыть задачу " + w.id);
  else if (addr) tips.push("Открыть разговор этой работы");
  // Слова про внешнюю сессию тут те же, что у чипа и у хвоста строки: одно и
  // то же не должно объясняться тремя способами (решение пользователя).
  if (!agentOwn(w)) tips.push(WORK_FOREIGN_TIP);
  if (tips.length) row.title = tips.join(". ");
  if (go) {
    row.classList.add("atalk");
    row.addEventListener("click", go);
  }
  const said = workLive(w);
  // Кружок несёт состояние цветом и бегом, и он же говорит его словами: чип
  // «активна» рядом повторял то же самое третий раз и из строки убран
  // (разбор пользователя), а знание никуда не делось.
  const dot = el("span", "dot " + said.dot);
  withTip(dot, said.word + ": " + workSaid(w, now).tip);
  // Кружок лежит в ячейке колонки состояния, а не сам ею работает: ячейка
  // держит ширину колонки, а кружку своя ширина в девять точек.
  const live = el("td", "live");
  live.append(dot);
  row.append(live);
  const box = el("td", "ab");
  const line = el("div", "l1");
  // Заголовок задачи идёт первым: имя сессии goal-DK-112 о занятии агента не
  // говорит ничего, и место ему в подписи.
  // Подпись это задача, а у сессии без задачи заголовок чата, который сервер
  // берёт той же лестницей, что список чатов (замечание 1 восьмого круга).
  line.append(el("span", "tt", w.title || w.id || w.note || "чат без задачи"));
  // Состояние стоит первым чипом, кроме идущей работы: у неё состояние несут
  // бегущий кружок строки и время работы справа, и слово «активна» между ними
  // было третьим указателем на одно и то же (разбор пользователя).
  const liveChipNode = workLive(w) === WORK_LIVE.busy ? null : workLiveChip(w, now);
  // Чипы лежат той же коробкой, что у строки доски и у записи накопителя:
  // россыпью рядом с заголовком они стояли своим зазором и на телефоне не
  // умели уехать под него отдельной строкой.
  const chips = [];
  if (liveChipNode) chips.push(liveChipNode);
  for (const chip of workChips(w)) chips.push(chip);
  if (chips.length) {
    const chipbox = el("span", "rchips");
    for (const chip of chips) chipbox.append(chip);
    line.append(chipbox);
  }
  // Подпись собирается узлами, а не одной строкой: номер задачи в ней это
  // ссылка, и склеенный текст ссылкой быть не может.
  const sub = el("div", "l2");
  if (w.id) sub.append(workTaskLink(project, w.id));
  // Род работы стоит словом сразу у номера: «DK-397, разговор» против номера
  // без приписки у той работы, которая задачу ведёт.
  const kind = workKindWord(w);
  if (w.id && kind) sub.append(document.createTextNode(", " + kind));
  const tail = workSub(w);
  if (tail) sub.append(document.createTextNode((w.id ? ", " : "") + tail));
  box.append(line, sub);
  row.append(box);

  // Дата последней активности одной колонкой: возраст сессии стоял слева своей
  // колонкой «Идёт», и человек прочитал две колонки как одну («показывают
  // похоже одно и то же»). Полезна из них вторая, а возраст уехал в подсказку
  // рядом с точным временем реплики.
  const act = el("td", "amoved");
  if (w.moved) {
    const age = workAge(w.started, now);
    const said = workSaid(w, now);
    act.append(withTip(el("span", "stale dashed", workMovedDay(w.moved)),
      whenTip(w.moved, now) + (age ? ", сессия идёт " + age : "") +
      (w.silent ? ", " + said.tip : "")));
  }
  row.append(act);
  const { cell: actsc, box: actsbox } = tblCell("aacts");
  // Хвост строки собран той же коробкой, что у строки доски: зазор кнопок
  // держит одно правило на все три раздела, а не своё в каждом.
  const acts = el("span", "racts");
  actsbox.append(acts);
  // Разговор есть у любой строки: и у работы из реестра, чью сессию дашборд не
  // видит, и у сессии без задачи. Вход в чат один на цель и задачу, это одна и
  // та же панель, а ручку для реплики выбирает она сама (DK-435). Панель
  // встаёт хвостом поверх текущего раздела, а не уводит на доску.
  if (addr) {
    acts.append(chatIconBtn("Чат агента", "Чат агента " + (w.id || w.session || ""),
      () => { openChat(chatAddr(project, addr)); }));
  }
  // Работа из реестра поднята мимо дашборда, и кнопки остановки у неё нет.
  // Словами это в строке больше не стоит: приписка занимала полстроки и ломала
  // ряд, а сказать ей было нечего сверх того, что видно по отсутствию кнопки
  // (замечание пользователя). Знание уехало в подсказку строки, где и лежат
  // остальные метаданные.
  if (workRunning(w)) {
    // Стоп значком, как и в строке доски: слово рядом с чатом и крестиком
    // забирало колонку под подпись, а знание уехало в подсказку.
    const stop = withTip(el("button", "btn btn-sm btn-danger btn-ico rstop"), "Стоп: " + STOP_TIP);
    stop.append(icon("i-stop"));
    stop.setAttribute("aria-label", "Стоп");
    stop.addEventListener("click", (ev) => {
      ev.stopPropagation();
      stopRun(project, w.id).catch(console.error);
    });
    acts.append(stop);
  } else {
    // Сессия живёт в нашей tmux, но ход в ней не идёт: «Стоп» ей не адресован,
    // а закрыть окно человеку было нечем вовсе (замечание пользователя: «я
    // ничего не могу сделать с этими сессиями»). Прежде кнопка стояла только у
    // строки с id сессии, и разговорные сессии конвейера, которых у сервера
    // большинство, оставались с одним «Стопом» от несуществующего хода.
    //
    // Работу, которую закрыть нечем, та же кнопка называет собой погашенной.
    // Прежде вместо неё стояла приписка «поднята вне дашборда», и это был
    // третий способ сказать одно и то же: чип «внешняя», подсказка строки и
    // слова в хвосте. Погашенная кнопка говорит «действия нет» короче любых
    // слов и не отнимает у строки колонку (решение пользователя).
    acts.append(closeSessionBtn(project, w));
  }
  row.append(actsc);
  return row;
}

// Идущий конвейер: работу подняла tmux-сессия дашборда, и ход в ней идёт.
// Кнопка у такой строки называется «Стоп», потому что снимает она работу, а не
// разговор. Разговорная сессия (talk) конвейером не считается: ход в ней
// кончился, осталось живое окно, и снимают его закрытием.
//
// Про ход спрашивается то же, что у строки доски и у полосы действий задачи:
// живое окно без хода это не работа, и «Стоп» ему не адресован. Прежде тут
// стояло одно существование сессии, и простаивающая сессия конвейера получала
// красный «Стоп» вместо закрытия окна.
function workRunning(w) {
  return Boolean(w && w.via === "tmux" && w.id && !w.talk && workOnRun(w));
}

// Есть ли у строки что снимать. Вопрос этот клиент больше не решает сам: имя
// tmux-сессии приезжает работой (Work.Tmux), и оно же есть и доказательство
// подъёма дашбордом, и то, что снимается. Прежде клиент выводил это из вида
// работы и наличия id сессии, а сервер называл своей всякую сессию с именем
// конвейера, и признак стоял на форме имени, а не на факте.
function workDrops(w) {
  return Boolean(w && w.tmux);
}

// Чужая работа это работа, которую дашборд не поднимал: у неё нет имени
// tmux-сессии, и потому нет ни закрытия, ни обещания его. Слова тут одни на
// все случаи: цикл цели, поднятый в другом месте, окно vscode и свой терминал
// закрываются одинаково, там же, где открыты, а три разных объяснения одного
// бессилия человек читал как три разных беды (решение пользователя).
const WORK_FOREIGN_TIP = "Работу поднимал не дашборд (своё окно, свой терминал, " +
  "цикл в другом месте): закрывается она там же, где открыта";

// Своя работа это та, чью сессию поднял дашборд: признак приезжает работой
// (own), им помечена строка чипом, и им же гасится кнопка закрытия.
function agentOwn(w) {
  return Boolean(w && w.own);
}

// Что видно в строке словами, по тому и ищем: заголовок работы, задача, проект
// и модель. Поиск раздела свой нарочно: поле шапки уводило отсюда в выдачу по
// доске, то есть отвечало не на тот вопрос, который тут задают (замечание
// пользователя).
function agentMatch(item, q) {
  if (!q) return true;
  const w = item.work;
  const hay = [w.title, w.id, w.note, item.project, w.model, w.session,
    w.sect, w.kind].filter(Boolean).join(" ").toLowerCase();
  return q.toLowerCase().split(/\s+/).filter(Boolean).every((word) => hay.includes(word));
}

// Таб сессий на доске проекта. Список один: происхождение видно чипом в
// строке, а вложенных табов «Дашборд» и «Прочие» тут больше нет, они делили
// один короткий список надвое. Чужие проекты сюда не попадают вовсе: их сессии
// видны переключением проекта, а сквозной обзор машины живёт общим списком
// разговоров в панели (решение пользователя).
// Порядок сессий на экране: сперва работающие, за ними ждущие ответа, дальше
// простаивающие, мёртвые в самом низу. Внутри группы свежий ход выше: список
// отвечает на вопрос «чем машина занята сейчас», и молчащий второй день
// разговор стоять над идущим ходом не должен. Работа, о состоянии которой
// сказать нечего, идёт к простаивающим, а не к мёртвым: неизвестность это не
// повод хоронить.
const WORK_LIVE_ORDER = { busy: 0, waiting: 1, idle: 2, dead: 3 };

function workOrder(w) {
  const said = WORK_LIVE_ORDER[w && w.live];
  return said === undefined ? WORK_LIVE_ORDER.idle : said;
}

// Порядок раздела правит шапка колонок, как правит его у доски и накопителя.
// Умолчание тут прежнее, по состоянию: список отвечает на вопрос «чем машина
// занята сейчас». Второй ключ на все колонки один, свежий ход выше: молчащий
// второй день разговор стоять над идущим ходом не должен ни в каком порядке.
function sortSessions(list) {
  const now = Math.floor(Date.now() / 1000);
  const valueOf = (item, col) => {
    const w = item.work;
    if (col === "title") return String(w.title || w.id || w.note || "");
    // Колонка «Идёт» это возраст сессии, а не время её начала: убыванием тут
    // встаёт самая давняя, у неё и спрашивают, что висит дольше всех. Работа
    // без времени начала идёт хвостом, возрастом её мерить нечем.
    if (col === "age") return w.started ? now - Number(w.started) : -1;
    // Последняя содержательная реплика. Работа, о которой не сказано ничего,
    // идёт хвостом при убывании, как всякое отсутствие значения.
    if (col === "moved") return Number(w.moved) || 0;
    return workOrder(w);
  };
  return tblSorted(list, "sess", valueOf,
    (a, b) => (b.work.moved || 0) - (a.work.moved || 0));
}

// Ключ строки: сессия, а у работы без своей сессии её вид с задачей. По нему
// перерисовка находит прежний узел, и строка, у которой ничего не изменилось,
// переживает обновление вместе с фокусом и подтверждением закрытия.
function workKey(w) {
  return w.session || (w.kind || "work") + "-" + (w.id || w.note || "");
}

function workSign(w, now) {
  return [w.live || "", w.moved || 0, w.title || "", w.sect || "", w.note || "",
    w.model || "", w.harness || "", w.talk ? 1 : 0, w.silent ? 1 : 0,
    workSaid(w, now).tail].join("|");
}

// Строки таба сессий: рисуются по месту, узел за узлом. Полная пересборка
// экрана тут запрещена ценой: список живой, он перерисовывается по кругу, и
// обход всего экрана на каждый тик это ровно те тормоза, которые лечила
// правка панели (замер poc_bench_chat).
function paintSessionRows(table, project, works, q) {
  const list = sortSessions(sessionsShown(project, works).map((w) => ({ project, work: w }))
    .filter((item) => agentMatch(item, q) && !sessGoneHides(item.work)));
  const now = Date.now();
  const rows = list.map((item) => ({
    key: workKey(item.work),
    sign: workSign(item.work, now),
    make: () => agentRow(item.project, item.work, now),
  }));
  if (!rows.length) {
    rows.push({
      key: "sess-empty",
      sign: q ? "q" : "all",
      make: () => {
        const band = tblBand("sess", "bempty");
        const empty = el("div", "empty");
        if (q) {
          empty.append(el("b", "", "По запросу ничего не нашлось."));
          empty.append(document.createTextNode(
            "Ищем по заголовку работы, задаче и модели."));
        } else {
          empty.append(el("b", "", "Сессий проекта сейчас нет."));
          empty.append(document.createTextNode(
            "Запустите задачу с доски: кнопка «В работу» есть в строке задачи и на её экране."));
        }
        band.cell.append(empty);
        return band.tr;
      },
    });
  }
  // Шапка едет вместе со строками, а не выше по экрану: живой опрос
  // перерисовывает таблицу по кругу, и шапка, положенная мимо него, теряла бы
  // подсветку выбранной колонки на первом же тике. Пустому списку шапка не
  // нужна: подписывать нечего.
  const parts = [{ key: "cols", sign: "cols", make: () => tblColgroup("sess") }];
  if (list.length) {
    parts.push({
      key: "sess-head",
      sign: tblHeadSign("sess"),
      make: () => tblHead("sess", () => { paintSessionRows(table, project, works, q); }),
    });
  }
  parts.push(tblBodyItem("sess-body", rows.map((r) => r.key + "=" + r.sign).join("\n"), rows));
  sync(table, parts);
}

function renderSessions(project, works, q) {
  const groups = document.getElementById("groups");
  // Счётчик таба считает то же, что показывает список: бадж «5» над списком из
  // двух строк отправлял бы человека искать пропавшие три.
  const live = sessionsShown(project, works);
  countsSet({ sess: live.length });
  const nodes = sync(groups, [{
    key: "board-kind",
    sign: [project, "sess", shownCounts.tasks, live.length,
      shownCounts.drafts].join("|"),
    make: () => boardKindBar(project, "sess"),
  }, {
    // Шапка и строки живут одной таблицей: список тут один, и колонка у
    // подписи со строкой общая.
    key: "sess-card",
    sign: "card",
    make: () => tblTable("sess"),
  }]);
  paintSessionRows(nodes[nodes.length - 1], project, works, q);
  watchSessions(project, q);
}

// Как часто открытый таб переспрашивает состояние сессий. Живой список это его
// смысл: сессия начала ход, поднялась наверх и позеленела, кончила, опустилась.
// Частота названа тут же, где и порядок, а рубеж простоя, с которого работа
// перестаёт считаться работой, живёт у сервера (workIdleAfter в board.go):
// вопросы это разные, и мерить их одним числом нельзя.
const SESS_POLL = 4000;

let sessPoll = null;
let sessWired = false;

// Опрос гаснет при уходе с таба вместе с остальными живыми потоками экрана, и
// сторожевая переменная тут та же, что у экрана черновика: таймер один на таб,
// сколько бы раз его ни перерисовали.
function watchSessions(project, q) {
  if (!sessWired) {
    sessWired = true;
    agentLive.push(() => {
      if (sessPoll !== null) sessPoll();
      sessPoll = null;
      sessWired = false;
    });
  }
  if (sessPoll !== null) return;
  sessPoll = pollOnce(SESS_POLL, () => {
    sessPoll = null;
    pollSessions(project, q).catch(console.error);
  });
}

// Заход опроса: работы спрашиваются своей ручкой, а не общим списком проектов,
// и приезжают в те же строки. Молчание сервера экран не трогает вовсе:
// следующий заход спросит снова, а стирать список ради обрыва связи незачем.
async function pollSessions(project, q) {
  const rt = route();
  if (!rt.sess || rt.proj !== project) return;
  const r = await api("/api/projects/" + encodeURIComponent(project) + "/works");
  const now = route();
  if (!now.sess || now.proj !== project) return;
  if (r.ok) renderSessions(project, r.body.works || [], q);
  else watchSessions(project, q);
}

// Остаток подписок (макет «00 Главная», блок в подвале боковой колонки). Имён
// харнесов тут нет ни одного: что показывать, целиком решает ответ сервера, а
// он собран из каталога снимков. На ноутбуке блок стоит в колонке над кнопкой
// выхода, на телефоне колонки нет вовсе, и то же самое едет карточкой на
// главную: остаток нужен как раз с телефона, чтобы понять, пора ли притормозить.
let quotaView = null;

// quotaWhen сжимает момент сброса до дня и месяца: в колонке шириной с ладонь
// год и минуты места не стоят, а полный момент остаётся подсказкой.
// Пороги свежести снимка одной точкой правды: зелёный до пятнадцати минут,
// жёлтый до сорока пяти, дальше красный.
const QUOTA_FRESH = 15 * 60;
const QUOTA_WARM = 45 * 60;

function quotaAgeClass(sec) {
  if (!sec && sec !== 0) return "";
  if (sec <= QUOTA_FRESH) return "q-fresh";
  if (sec <= QUOTA_WARM) return "q-warm";
  return "q-old";
}

function quotaWhen(reset) {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(reset || "");
  return m ? m[3] + "." + m[2] : "";
}

// Имя бакета для показа: приставка «window» у окна подписки занимала треть
// строки и не влезала по ширине колонки, а сказать ей было нечего (замечание
// пользователя). Ключи данных при этом прежние: режется только показ.
function bucketWord(name) {
  return String(name || "").replace(/^window/, "");
}

// Имя рублёвой строки для показа: window5h_rub это траты за пятичасовое окно,
// balance_rub остаток баланса. Хвост _rub режется вместе с ним, а час окна
// пишется по-русски. Провайдер с оплатой с баланса платит токенами с
// пополняемого счёта, и строки этого типа у всех таких провайдеров одни.
function rubWord(name) {
  const word = String(name || "").replace(/^window/, "").replace(/_rub$/, "");
  const win = /^(\d+)h$/.exec(word);
  return win ? "за " + win[1] + " ч" : word;
}

// Строки подписки для показа. У провайдера с оплатой с баланса нет процентов
// подписки: траты уходят в окно и остаток рублями, и процент бюджета рядом с
// ними читался бы как чужая шкала. Остальным подпискам нужны все строки.
function quotaShowBuckets(h) {
  const all = (h && h.buckets) || [];
  const rub = all.filter((b) => b.is_rub);
  if (rub.length) return rub;
  // Кредитные строки пакета Token Plan расходуются показом плана: сырыми они
  // читались бы трёмя голыми числами без процента и темпа.
  const plain = all.filter((b) => !b.is_cred);
  return plain.length ? plain : all;
}

// fmtCred сжимает число кредитов до порядка B и M: лимит пакета живёт в
// миллиардах, траты окна в миллионах, и полные числа в колонку шириной с
// ладонь не влезали (макет DK-1304). Порядок и есть подпись числа.
function fmtCred(n) {
  if (n >= 1e9) return Math.round(n / 1e8) / 10 + "B";
  if (n >= 1e6) return Math.round(n / 1e5) / 10 + "M";
  return String(n);
}

// tempoClass даёт точке темпа цвет и класс макета: медленный расход синий,
// ровный зелёный, быстрый жёлтый. Цвет говорит то же, что слово, и виден с
// угла; резкий перерасход держит красный в запасе.
function tempoClass(word) {
  if (word === "медленно") return "slow";
  if (word === "быстро") return "fast";
  return "ok";
}

// meterClass даёт заливке градусника цвет по проценту: до семидесяти процентов
// обычный, дальше жёлтый, за девяносто красный. Границы макета DK-1304.
function meterClass(pct) {
  if (pct > 90) return "d";
  if (pct > 70) return "w";
  return "";
}

// planRows рисует показ пакета кредитов двумя строками макета A. Имя пакета
// стоит в скобках у имени подписки (см. quotaNodes). Первая строка несёт
// траты окна и остаток парой «2.3B/5.0B», вторая процент с тремя знаками,
// градусник и слово темпа с цветной точкой.
function planRows(h) {
  const p = h.plan;
  const out = [];
  const tp = el("div", "tp tpA");
  const row1 = el("div", "tp-row");
  const left1 = el("span", "tp-left");
  left1.append(el("span", "k", "за " + (p.window || "5ч")));
  left1.append(el("b", "", p.spent_text || fmtCred(p.spent_5h)));
  row1.append(left1);
  const right1 = el("span", "tp-right");
  right1.append(el("span", "k", "осталось"));
  const pair = p.pair_text || (fmtCred(p.left) + "/" + fmtCred(p.limit || p.left));
  const pairEl = el("b", "", pair);
  pairEl.title = "остаток " + p.left + " из лимита " + (p.limit || p.left) + " кредитов";
  right1.append(pairEl);
  row1.append(right1);
  tp.append(row1);
  const row2 = el("div", "tp-row");
  const pctLeft = el("span", "tp-left");
  pctLeft.append(el("b", "", p.pct_text || (p.pct.toFixed(3) + "%")));
  row2.append(pctLeft);
  const meter = el("span", "meter");
  const fill = el("i", meterClass(p.pct));
  fill.style.width = Math.max(0, Math.min(100, p.pct)) + "%";
  meter.append(fill);
  row2.append(meter);
  if (p.tempo) {
    const pace = el("span", "pace");
    pace.append(el("span", "dot " + tempoClass(p.tempo)));
    pace.append(el("span", "k", "темп:"));
    pace.append(el("span", "w", p.tempo));
    pace.title = "скорость последних часов против ровного расхода до сброса";
    row2.append(pace);
  }
  tp.append(row2);
  out.push(tp);
  // Чего-то из чисел в снимке нет, и это названо словами: молчаливое поле
  // читалось бы нулём, а ноль у остатка это «лимит исчерпан».
  if (p.note) out.push(el("div", "qnote", p.note));
  return out;
}

function quotaRow(b) {
  const row = el("div", "qrow" + (b.expired ? " expired" : ""));
  if (b.is_cred) {
    const name = el("em", "", bucketWord(b.name));
    name.title = b.name;
    row.append(name);
    row.append(el("b", "", fmtCred(b.cred || 0) + (b.window ? " за " + b.window : "")));
    return row;
  }
  if (b.is_rub) {
    // Рублёвая строка провайдера с оплатой с баланса: сумма деньгами, без
    // градусника и даты сброса, окно у суммы своё и не сбрасывается само.
    const name = el("em", "", rubWord(b.name));
    name.title = b.name;
    row.append(name);
    row.append(el("b", "", (b.rub || 0) + " руб"));
    return row;
  }
  const name = el("em", "", bucketWord(b.name));
  name.title = b.name;
  row.append(name);
  const meter = el("span", "meter");
  const fill = el("i");
  fill.style.width = Math.max(0, Math.min(100, b.used_pct)) + "%";
  meter.append(fill);
  row.append(meter);
  row.append(el("b", "", b.used_pct + "%"));
  const when = quotaWhen(b.reset);
  if (when) {
    // Прошедший сброс подписывается словами: окно уже сбросилось, процент в
    // снимке со времени до сброса, и рисовать его как живой «до даты» значило
    // бы показывать потраченным то, что подписка уже вернула (DK-633).
    const res = el("span", "qres" + (b.expired ? " stale" : ""),
      (b.expired ? "сброшен " : "до ") + when);
    res.title = b.expired
      ? "окно сбросилось " + b.reset + ", цифра со времени до сброса и ждёт пересъёма"
      : "сброс " + b.reset;
    row.append(res);
  }
  return row;
}

// quotaNodes собирает узлы блока. Пустота тут говорит словами, какая она:
// каталога снимков нет, каталог пуст и снимок без бакетов это три разных
// причины, и молчащий блок был бы неотличим от отработавшего.
// Все подписки машины со снимками и без: снимки приходят ответом ручки, а
// список подписок тем же ответом, из которого собрана кнопка запуска. Подписка
// без снимка это не пропуск строки, а неизвестный остаток, и сказано это
// словами (замечание пользователя: цифры подписки без съёмщика выглядели
// такими же свежими, как у снимаемой тиком демона).
function quotaEvery(view) {
  const list = ((view && view.harnesses) || []).slice();
  const seen = new Set(list.map((h) => h.name));
  for (const h of harnesses()) {
    if (seen.has(h.name)) continue;
    list.push({ name: h.name, missing: true, buckets: [],
      note: "снимка нет: остаток неизвестен, снять командой agentctl quota refresh" });
  }
  list.sort((a, b) => String(a.name).localeCompare(String(b.name)));
  return list;
}

// Развёрнута ли причина отказа. Состояние живёт снаружи блока: плашка
// перерисовывается на каждом ответе ручки, и раскрытое человеком схлопывалось бы
// у него под рукой.
let quotaWhyOpen = false;

// quotaFailNodes собирает отказ обновления. На экране несколько слов, причина
// приходит нажатием: тот, кто отказал, пишет человеку в терминал целым абзацем,
// и абзац этот вставал в колонку шириной с ладонь портянкой (замечание
// пользователя).
function quotaFailNodes(fail) {
  const bad = el("div", "qnote qfail");
  bad.append(el("span", "", fail.reason));
  const why = [];
  if (fail.detail) why.push(fail.detail);
  if (fail.age) why.push("последняя попытка " + fail.age + " назад");
  if (fail.dir) why.push("каталог вызова " + fail.dir);
  bad.title = why.join(", ");
  const out = [bad];
  if (!why.length) return out;
  const more = el("button", "qwhy-b", quotaWhyOpen ? "скрыть" : "почему");
  more.onclick = () => {
    quotaWhyOpen = !quotaWhyOpen;
    paintQuota();
  };
  bad.append(more);
  if (quotaWhyOpen) out.push(el("div", "qnote qwhy", why.join("; ")));
  return out;
}

// quotaTook это час и минута снимка: человеку важнее знать, что цифры от 18:51,
// чем почему они не поехали дальше (замечание пользователя).
function quotaTook(taken) {
  const m = /T(\d{2}:\d{2})/.exec(taken || "");
  return m ? m[1] : "";
}

function quotaNodes(view, withHead) {
  // Заголовок нужен карточке на главной, а в колонке его несёт шапка раздела.
  const out = withHead ? [el("h4", "", "Подписки")] : [];
  if (!view) {
    out.push(el("div", "qnote", "снимки читаются..."));
    return out;
  }
  if (view.note) out.push(el("div", "qnote", view.note));
  // Отказ обновления стоит прямо в плашке, над снимками: возраст снимка тут и
  // так написан, а без причины он читался как «дашборд забыл про квоту». В
  // журнале эта же строка лежала одна и та же каждые десять минут, а человек
  // смотрел на трёхчасовой снимок и объяснения не имел (живой случай).
  if (view.fail && view.fail.reason) {
    out.push(...quotaFailNodes(view.fail));
  }
  for (const h of quotaEvery(view)) {
    out.push(el("div", "qsub", h.plan ? h.name + " (Token Plan)" : h.name));
    // Подписка без снимка стоит строкой со словами, а не пропуском: список
    // снимков собирается по файлам каталога, и подписка без съёмщика не
    // попадала в него вовсе, а молчание читалось как «всё в порядке».
    if (h.missing) {
      out.push(el("div", "qnote stale", h.note || "снимка нет: остаток неизвестен"));
      continue;
    }
    if (h.plan) {
      out.push(...planRows(h));
    } else {
      for (const b of quotaShowBuckets(h)) out.push(quotaRow(b));
    }
    // Возраст снимка виден цветом, а не словом «протух»: слово ничего не
    // говорило о том, насколько всё плохо, и стояло почти всегда (замечание 21).
    const note = el("div", "qnote");
    // Давность снимка стоит цифрой у каждой подписки, и сравнение человек
    // делает сам: приписка «раньше остальных» у старшего была лишним словом.
    if (h.age) {
      const took = quotaTook(h.taken);
      note.append(el("span", "qage " + quotaAgeClass(h.age_sec),
        (took ? "снимок от " + took + ", " : "снимок ") + h.age + " назад"));
    }
    const rest = [];
    // Причина остаётся словами там, где возрасту верить нельзя вовсе: часы
    // разошлись, момента снятия нет.
    if (h.note) rest.push(h.note);
    for (const w of h.warns || []) rest.push(w);
    if (rest.length) note.append(el("span", "", (h.age ? ", " : "") + rest.join(", ")));
    out.push(note);
  }
  return out;
}

// paintQuota рисует блок там, где он сейчас есть: колонка стоит над любым
// экраном, карточка живёт только на главной и несёт свой заголовок, потому что
// шапки раздела колонки на ней нет.
function paintQuota() {
  const col = document.getElementById("quota");
  if (col) col.replaceChildren(...quotaNodes(quotaView, false));
  const card = document.getElementById("quota-card");
  if (card) card.replaceChildren(...quotaNodes(quotaView, true));
}

async function refreshQuota() {
  const r = await api("/api/quota");
  quotaView = r.body;
  paintQuota();
}

// Ресурсы машины (DK-1388): кольца процессора и памяти у иконки dk, раздел
// колонки с полосами владельцев и топом сессий, карточка на главной для узкого
// экрана. Съём живой: сессия пошла, машина приподнялась, кольцо налилось, и
// частота та же, что у списка сессий, чтобы обе картины двигались разом.
const RES_POLL = 2500;

let resView = null;

// Пороги цвета колец те же, что у градусников квоты: зелёный до семидесяти,
// янтарный до девяноста, дальше красный. Кольцо тонкое, и цвет в нём читается
// с угла, раньше самих чисел.
function ringLevel(pct) {
  if (pct > 90) return "d";
  if (pct > 70) return "w";
  return "";
}

// Процент кольцами и строками круглым: доли процента на кольце шириной в
// ладонь не читаются, а дрожание последнего знака отвлекает.
function resPct(pct) {
  return Math.round(pct || 0) + "%";
}

// Гигабайты числом с одним знаком после запятой: десятичная дробь с запятой,
// точка читалась бы чужой. Единицу дописывает вызывающий: одиночный объём
// несёт её сам, а пара «занято/свободно» делит одну на двоих.
function resGB(kb) {
  return (Math.round((kb || 0) / 104857.6) / 10).toFixed(1).replace(".", ",");
}

// Объём из килобайтов: гигабайты с одним знаком после запятой, мегабайты
// целыми.
function resKB(kb) {
  if (kb >= 1024 * 1024) return resGB(kb) + " ГБ";
  if (kb >= 1024) return Math.round(kb / 1024) + " МБ";
  return (kb || 0) + " КБ";
}

// Пара «занято/свободно» одной единицей на двоих: от гигабайта доли едут
// гигабайтами с одним знаком, меньше гигабайта мегабайтами целыми. Единицу
// выбирает большая доля: на машине с десятками гигабайт мегабайты вытягивали
// строку зря, а меньшая доля в гигабайтах остаётся короткой «0,2» (возврат
// человека 2026-10-17). Формат чисел общий с объёмами владельцев рядом.
function resPair(usedKb, freeKb) {
  const big = Math.max(usedKb || 0, freeKb || 0) >= 1024 * 1024;
  const part = (kb) => (big ? resGB(kb) : String(Math.round((kb || 0) / 1024)));
  return part(usedKb) + "/" + part(freeKb) + (big ? " ГБ" : " МБ");
}

// Сворачивание разделов колонки: проекты, ресурсы и подписки. Состояние
// помнится тем же способом, что и свёрнутая колонка, а ресурсы встречают
// свёрнутыми: проценты машины видны кольцами у иконки dk, остальное
// разворачивается по спросу.
const SECT_KEY = "devkit.fold.";

function sectDefault(name) {
  return name === "res";
}

function sectFolded(name) {
  try {
    const v = localStorage.getItem(SECT_KEY + name);
    return v === null ? sectDefault(name) : v === "1";
  } catch (err) {
    // Приватное окно запрещает хранилище: разделы живут умолчаниями.
    return sectDefault(name);
  }
}

function putSectFold(name, off) {
  const sect = document.getElementById("sect-" + name);
  if (sect && sect.classList) sect.classList.toggle("folded", off);
  const head = document.getElementById(name + "-head");
  if (head) head.setAttribute("aria-expanded", off ? "false" : "true");
}

function foldSect(name, off) {
  try {
    localStorage.setItem(SECT_KEY + name, off ? "1" : "0");
  } catch (err) {
    // Память недоступна: на этот заход раздел всё равно свернётся.
  }
  putSectFold(name, off);
}

// Кольца у иконки dk: внешнее это процессор, внутреннее память. Оба тонкие,
// буквы dk остаются центром, клик по-прежнему ведёт на главную, а числа едут
// подсказкой наведения.
const RES_RING_OUT = 15.2;
const RES_RING_IN = 11.6;
const RES_RING_W = 1.6;

// Узлы колец держатся прямыми ссылками, а не выборкой по классу: составной
// селектор у дуги нужен только чтобы её перечитать, а перечитывать нечего,
// всё живёт с момента постройки.
const resRingNodes = new Map();

function resRings(logo) {
  let rings = resRingNodes.get(logo);
  if (!rings) {
    const svg = svgEl("svg", "lrings");
    svgAttrs(svg, { viewBox: "0 0 34 34", "aria-hidden": "true" });
    const mk = (cls) => {
      const c = svgEl("circle", cls);
      svg.append(c);
      return c;
    };
    rings = {
      cpuTrack: mk("track cpu"),
      cpuArc: mk("arc cpu"),
      ramTrack: mk("track ram"),
      ramArc: mk("arc ram"),
    };
    logo.append(svg);
    resRingNodes.set(logo, rings);
  }
  return rings;
}

// Дуга кольца по проценту: доля длины окружности, старт с двенадцати часов
// держит поворот самого узла.
function resArc(node, r, pct) {
  const len = 2 * Math.PI * r;
  const span = len * Math.max(0, Math.min(100, pct || 0)) / 100;
  svgAttrs(node, {
    cx: 17, cy: 17, r: r.toFixed(1), fill: "none", "stroke-width": RES_RING_W,
    "stroke-dasharray": span.toFixed(2) + " " + (len - span).toFixed(2),
  });
}

function paintResRings() {
  const v = resView;
  const cpu = v && v.cpu ? v.cpu.pct : 0;
  const mem = v && v.mem ? v.mem.pct : 0;
  for (const id of ["logo-side", "logo-top"]) {
    const logo = document.getElementById(id);
    if (!logo) continue;
    const rings = resRings(logo);
    resArc(rings.cpuTrack, RES_RING_OUT, 100);
    resArc(rings.ramTrack, RES_RING_IN, 100);
    resArc(rings.cpuArc, RES_RING_OUT, cpu);
    resArc(rings.ramArc, RES_RING_IN, mem);
    rings.cpuArc.setAttribute("class", "arc cpu " + ringLevel(cpu));
    rings.ramArc.setAttribute("class", "arc ram " + ringLevel(mem));
    // Подсказка логотипа держит и переход, и числа: наведение спрашивает
    // «что это», и ответ обязан назвать обе вещи.
    const parts = ["На главную"];
    if (v) {
      let line = "процессор " + resPct(cpu) + ", память " + resPct(mem);
      if (v.mem && v.mem.total_kb) line += " из " + resKB(v.mem.total_kb);
      parts.push(line);
    }
    if (v && v.note) parts.push(v.note);
    logo.title = parts.join("\n");
  }
}

// Слова и цвета владельцев полос: сервер шлёт ключи, показ держит клиент.
// Цвет владельца это его имя, а не степень нагрузки: степень красит кольца,
// и одна шкала на два смысла читалась бы сменой владельца на перегрузе.
const RES_PARTS = {
  sessions: ["сессии", "p-sess"],
  dashboard: ["дашборд", "p-dash"],
  other: ["прочее", "p-other"],
};

// Одна полоска владельца: та же шкала, что у кольца, и тот же цвет, что у
// слова в строке. Перед линией стоит значок метрики: у квотных строк на этом
// месте подпись бакета, и полоска повторяет их строй (возврат 2026-10-17).
function resBar(pct, cls, val, ico) {
  const line = el("span", "rline");
  if (ico) line.append(icon(ico));
  const meter = el("span", "meter");
  const fill = el("i", cls);
  fill.style.width = Math.max(0, Math.min(100, pct)) + "%";
  meter.append(fill);
  line.append(meter, el("b", "", val));
  return line;
}

// Таблица владельцев: строка на владельца, слово названо один раз, а процессор
// и память едут двумя плотными полосками в той же строке. Прежде два блока
// повторяли друг друга строем и различались одними цифрами (возврат человека
// 2026-10-16). Значения различаются сами: процент это процессор, объём память.
// Класс строки свой, а не rrow: то имя несёт строка ранговой карточки, её
// поздние правила каскадом дули строку владельца паддингами (возврат 2026-10-17).
// Сводка стоит только здесь, в теле раздела: проценты машины видны кольцами у
// иконки dk, и заголовок раздела своей строки с числами не несёт (возврат
// 2026-10-17).
function resOwners(view) {
  const cpu = view.cpu || {};
  const mem = view.mem || {};
  const sum = el("div", "rsum");
  sum.append(icon("i-cpu"), el("b", "", resPct(cpu.pct)),
    icon("i-ram"), el("b", "", resPct(mem.pct)));
  if (mem.total_kb) {
    sum.append(el("span", "", resPair(mem.used_kb, mem.total_kb - mem.used_kb)));
  }
  const out = [sum];
  for (const p of cpu.parts || mem.parts || []) {
    const [word, cls] = RES_PARTS[p.name] || [p.name, ""];
    const row = el("div", "rowner");
    row.append(el("em", "", word));
    const dual = el("span", "rdual");
    dual.append(resBar(p.cpu_pct, cls, resPct(p.cpu_pct), "i-cpu"));
    const mpct = mem.total_kb ? p.rss_kb / mem.total_kb * 100 : 0;
    dual.append(resBar(mpct, cls, resKB(p.rss_kb), "i-ram"));
    row.append(dual);
    out.push(row);
  }
  return out;
}

// Топ сессий по памяти: имя ведёт в разговор сессии, проект разговора называет
// сервер, и чужая доска едет в адресе разделителем. Второй показатель стоит
// подсказкой на имени (возврат человека 2026-10-16: топ по процессору места
// занимал много, а пользы не нёс). Модификатор строки свой, а не rtop: то имя
// несёт шапка ранговой карточки, её правила дули строку топа отступами
// (возврат 2026-10-17).
function resTop(rows) {
  if (!rows || !rows.length) return [];
  const out = [el("div", "qsub", "Сессии по памяти")];
  for (const r of rows) {
    const row = el("div", "qrow rtopmem");
    const name = el("button", "alink", r.name || r.id);
    name.type = "button";
    name.title = "Открыть разговор сессии, процессор " + resPct(r.cpu_pct);
    name.addEventListener("click", () => {
      const at = shownProject || route().proj;
      openChat(r.proj && r.proj !== at ? r.proj + CHAT_PROJ_SEP + r.id : r.id);
    });
    row.append(name);
    row.append(el("b", "", resKB(r.rss_kb)));
    out.push(row);
  }
  return out;
}

// Тело раздела ресурсов: отказ съёма словами, таблица владельцев, число
// живых сессий и топ по памяти. Средней нагрузки в разделе нет: человек
// назвал строку ненужной, кольца у иконки дают картину машины (возврат
// 2026-10-17).
function resNodes(view) {
  if (!view) return [el("div", "qnote", "ресурсы читаются...")];
  const out = [];
  if (view.note) out.push(el("div", "qnote", view.note));
  out.push(...resOwners(view));
  if (view.sessions) out.push(el("div", "rload", "живых сессий " + view.sessions));
  out.push(...resTop(view.top_mem));
  return out;
}

// paintResources рисует всё, что у ресурсов есть: кольца у иконок, тело
// развёрнутого раздела и карточку на главной.
function paintResources() {
  paintResRings();
  const v = resView;
  const col = document.getElementById("res");
  if (col) col.replaceChildren(...resNodes(v));
  const card = document.getElementById("res-card");
  if (card) card.replaceChildren(el("h4", "", "Ресурсы машины"), ...resNodes(v));
}

async function pollResources() {
  const r = await api("/api/resources");
  // Молчание сервера экран не трогает: следующий круг спросит снова, а стирать
  // кольца ради обрыва связи незачем.
  if (r.ok) {
    resView = r.body;
    paintResources();
  }
}

// Сколько отказов связи подряд экран терпит молча. Одиночный отказ это штатная
// жизнь ноутбука: он засыпает, сеть моргает, а сам дашборд перезапускается на
// каждом выкате, и уведомления о таком человек не заказывал («зачем о штатной
// ситуации делать уведомление», замечание пользователя). Экран просто ходит
// заново, а сказать словами есть о чём, только когда связь не вернулась за
// несколько заходов подряд.
const LOST_TRIES = 3;

// Пауза между молчаливыми повторами: три захода с ней укладываются примерно в
// десять секунд, то есть говорить экран начинает тогда же, когда человек и сам
// заметит, что данные не едут.
const LOST_RETRY = 3000;

let lostTries = 0;
let lostTimer = null;

// Повтор захода после отказа связи. Таймер один: заходов бывает несколько
// (фокус окна, опрос), и каждый заводил бы свой.
function lostAgain() {
  if (lostTimer !== null) return;
  lostTimer = setTimeout(() => {
    lostTimer = null;
    refresh().catch(console.error);
  }, LOST_RETRY);
}

// Связь вернулась: счётчик обнуляется, а карточка уходит сама. Экран после
// удачного захода собирается заново и снял бы её и так, но экраны собираются
// по-разному, и надёжнее снять её тут одним местом.
function lostGone() {
  lostTries = 0;
  const card = lostCard();
  if (card && card.remove) card.remove();
}

// Карточка потери связи, если она стоит на экране. Ищется она среди прямых
// детей списка: своего ключа перерисовки у неё нет, она гостья на чужом экране.
function lostCard() {
  const groups = document.getElementById("groups");
  for (const kid of (groups && groups.children) || []) {
    if (String(kid.className || "").split(" ").includes("lostc")) return kid;
  }
  return null;
}

// Устойчивый отказ связи одной спокойной строкой. Это не поломка, а временная
// потеря связи (типовой случай это наш же перезапуск при выкате), поэтому вид
// у карточки спокойный, а не красный. Перечисление причин ушло в подсказку:
// поверх интерфейса оно разрасталось красной простынёй на пол-экрана
// (замечание пользователя).
function showLost(why) {
  const groups = document.getElementById("groups");
  const had = lostCard();
  const card = had || el("div", "card lostc");
  card.replaceChildren();
  const line = el("div", "lostline", "связь с дашбордом прервалась, экран обновится сам");
  withTip(line, why || "");
  card.append(line);
  if (!had) groups.append(card);
}

function showError(text) {
  const groups = document.getElementById("groups");
  // Экран уходит целиком, вместе с ним и живые потоки: чат свою ленту при
  // обновлении переживает, но пережить снятый с экрана разговор она не может.
  closeAgentLive();
  groups.replaceChildren();
  const card = el("div", "card");
  card.append(el("div", "error", text));
  groups.append(card);
}

// Проект, который сейчас на экране: по нему разделы боковой колонки строят
// свой переход, когда в хэше проекта ещё нет.
let shownProject = "";

// Доска и живые работы последнего обхода: панель разговора рисуется после
// экрана и берёт их отсюда, а не ходит за ними второй раз. Экран, которому
// доска не нужна (накопитель, поиск, лента), оставляет их пустыми, и панель
// тогда спрашивает доску сама.
let shownBoard = null;
let shownWorks = [];

// Экран, который сейчас нарисован: по нему обновление отличает перечитанное
// от перехода. Тому же экрану возвращается место и фокус, а переход открывает
// новый экран сверху и снимает живые потоки прежнего.
let shownScreen = "";

// Запрос, с которым экран нарисован: выдача поиска и раздел «Агенты» держат
// набранное в адресе, а в ключ экрана оно не входит.
let shownQuery = "";

function screenKey(rt) {
  // Запрос в ключ не входит: набор буквы это не переход на другой экран, и
  // выдача обязана перерисоваться по месту, а не собраться заново под пальцем.
  // Разговора в ключе нет вовсе: панель это хвост адреса, она стоит своим
  // узлом и своими потоками, а экран под ней от её открытия не меняется и
  // собираться заново не должен.
  return [rt.proj, rt.id, rt.home, rt.agents, rt.feed, rt.make, rt.drafts, rt.sess,
    rt.find, rt.draft, rt.prepared, rt.doc, rt.path, rt.lldList].join("|");
}

// Обновление экрана с сохранением места: перерисовка идёт по месту, а те
// экраны, что собираются целиком, теряют прокрутку на опустевшем списке, и
// она возвращается снимком. Переход это другой экран, ему прежнее место не
// принадлежит.
async function refresh() {
  // Пока строку держат, экран не перерисовывается вовсе: перерисовка увела бы
  // из-под пальца и саму строку, и щели с коридором, нарисованные по той
  // доске, с которой жест считает. Обновление вернётся сразу после броска, его
  // зовёт и сама правка.
  if (dragOn()) return;
  const was = shownScreen;
  const snap = viewSnap();
  try {
    await paint();
  } finally {
    if (shownScreen === was) viewBack(snap);
    else if (snap.groups) snap.groups.scrollTop = 0;
  }
  // Панель рисуется после экрана и по тому же обходу: доска и живые работы у
  // неё уже прочитаны, а открытую панель перерисовка экрана не трогает.
  await paintChat(shownProject, route().chat, shownBoard, shownWorks);
}

async function paint() {
  const rt = route();
  const screen = screenKey(rt);
  // Живые потоки закрываются при уходе с экрана, а не на каждом обновлении:
  // чат свою ленту, очередь исходящих и поле ввода переживает целиком, и
  // рвать ради перечитанной доски поток событий незачем (DK-316). Экран агента
  // держит так же журнал, ленту разговора и снимок tmux (DK-290), а экран
  // черновика снимок tmux с ходом груминга. Остальные экраны собираются
  // заново, и их потоки перед сборкой снимаются.
  // Живые потоки экрана закрываются при уходе с него, а не на каждом
  // обновлении: экран черновика держит хвост груминга, и рвать его ради
  // перечитанной доски незачем (DK-316). Панель разговора живёт своим списком
  // потоков и сюда не входит вовсе.
  // Экран задачи держит свои потоки так же, как экран черновика: журнал витка
  // и план агента живут, пока экран стоит. Обновление по фокусу окна экран не
  // пересобирает (DK-411), и рвать ради него журнал незачем; собирая экран
  // заново, renderTask снимает потоки сам.
  if (screen !== shownScreen || !(rt.draft || rt.id)) closeAgentLive();
  // Выбор черновиков это намерение сейчас, а не настройка: смена экрана его
  // снимает. Перерисовка того же экрана (обновление по фокусу окна, ответ
  // сервера) выбор переживает, иначе отметки таяли бы под рукой.
  if (screen !== shownScreen) {
    draftPick.clear();
    draftBarPaint = null;
  }
  // Прежний экран нужен ниже: оболочку задачи ставит только переход, а
  // обновление того же экрана (фокус окна, опрос) стирало бы ею уже собранную
  // форму.
  const wasScreen = shownScreen;
  // Переход это всегда сборка заново: под тем же ключом экрана лежит теперь
  // разметка соседнего раздела (доска сменилась накопителем и вернулась), и
  // отпечаток прошлой отрисовки к ней не относится.
  if (screen !== wasScreen) boardPainted = { screen: "", sign: "" };
  shownScreen = screen;
  // Запрос в ключ экрана не входит нарочно (набор буквы это не переход), но
  // помнить набранное всё равно надо: по нему обновление отличает «сменился
  // один хвост разговора» от «человек набрал следующую букву».
  shownQuery = rt.q || "";
  // Колонка возвращается к общему виду до развёртки экрана: класс «home»
  // вешает только главная, и оставшийся на чужом экране он растягивал бы
  // отступы его карточек.
  document.getElementById("groups").className = "groups";
  // Поле шапки всегда отражает адрес экрана: запрос живёт в адресе (образец
  // раздела «Агенты»), переживает переход на форму и возврат кнопкой «назад»,
  // а у экранов без запроса поле пустеет. Прежде после возврата с формы в поле
  // оставалась строка поиска при полном списке, и поле противоречило выдаче
  // (замечание пользователя). Набираемое под фокусом не трогается.
  const hq = document.getElementById("hq");
  if (hq && document.activeElement !== hq && hq.value !== shownQuery) hq.value = shownQuery;
  // Слова в пустом поле называют то, что оно ищет по месту: в разделе «Агенты»
  // оно фильтрует сессии раздела (findGo), и «Поиск задач» обещал бы там выдачу
  // по доске. Значения поля это не касается, его правит синхронизация выше.
  if (hq) {
    hq.placeholder = rt.sess ? "Поиск сессий" : "Поиск задач";
    hq.setAttribute("aria-label", rt.sess
      ? "Поиск по сессиям проекта"
      : "Поиск по доске, черновикам и архиву");
  }
  const hqClear = document.getElementById("hq-clear");
  if (hqClear) hqClear.hidden = !(hq && hq.value);
  shownBoard = null;
  shownWorks = [];
  // Экран задачи по ссылке из ленты это самый частый переход дашборда, и ждать
  // ради него полного обхода сети незачем: человек жаловался на две-три
  // секунды до формы при ручках сервера в десятки миллисекунд (замер
  // poc_bench_task). Оболочка встаёт в тот же ход, до единого запроса, а сама
  // строка едет своей ручкой параллельно списку проектов, а не после него.
  // Правку в форме оболочка не трогает: перерисовка стёрла бы набранное.
  // Проект берётся из адреса, и первый заход по ссылке (открытая вкладка,
  // закладка) идёт этой же дорогой: имя проекта в адресе уже есть, а не
  // нашлось оно на машине, значит экран заменит собой отказ.
  const quick = Boolean(rt.id && !rt.feed && rt.proj &&
    (!shownProject || rt.proj === shownProject) &&
    !(taskDraft.id === rt.id && taskDraft.dirty));
  // Заказ, которого никто не дождался (ушли с экрана, не приехал список
  // проектов), не должен падать необработанным обещанием: отказ едет тем же
  // видом, каким его отдаёт api, и экран задачи покажет его словами.
  const pre = quick ? api(taskPath(rt.proj, rt.id)).catch((err) => ({
    ok: false, status: 0, body: { error: String((err && err.message) || err) },
  })) : null;
  if (quick && screen !== wasScreen) taskShell(rt.proj, rt.id);
  const list = await api("/api/projects");
  // Ответ мог приехать после ухода с экрана: обход идёт и по фокусу окна, и по
  // опросу, и рисовать им чужой экран нельзя (замечание пользователя про
  // «в корнях конфига не нашлось ни одной доски» при живых досках).
  if (screenKey(route()) !== screen) return;
  const body = list.body || {};
  // Список не приехал вовсе (обрыв связи, отказ входа перед сервером) это не
  // пустой конфиг: молчание сети и «досок нет» разные вещи, и вторая фраза тут
  // врала бы про настройку. Уже показанное при этом остаётся на экране: экран
  // не должен пустеть от одного неудачного захода.
  if (!list.ok) {
    const why = body.error || ("сервер не ответил (" + list.status + ")");
    lostTries += 1;
    // Уже показанное остаётся на экране в любом случае: экран не должен
    // пустеть от неудачного захода.
    lostAgain();
    // Одиночный отказ проходит молча: экран сам сходит ещё раз.
    if (lostTries < LOST_TRIES) return;
    // Связи нет уже несколько заходов подряд: сказать пора, но одной строкой и
    // спокойным видом. Пустому экрану строка встаёт карточкой, а на собранном
    // хватает той же строки поверх него.
    if (document.getElementById("groups").children.length && !lostCard()) {
      sayResult("связь с дашбордом прервалась, экран обновится сам", false);
      return;
    }
    headName("Связи нет");
    showLost(why);
    return;
  }
  lostGone();
  const projects = body.projects || [];
  // Префиксы досок оседают тут: по ним автоссылка в реплике узнаёт ID задачи и
  // выбирает проект, чья это доска.
  rememberPrefixes(projects);
  const current = currentProject(projects);
  // Проект помнится и на главной: с неё раздел «Доска» ведёт на тот проект,
  // который откроется по имени, а не на пустой хэш.
  shownProject = current ? current.name : "";
  // Точка на колокольчике живёт отдельно от экрана: она нужна и на доске, и на
  // главной, а ждать её ответа экрану незачем.
  refreshBellDot().catch(console.error);
  // Полка ждущих живёт тем же порядком: она стоит над любым экраном, и держать
  // экран ради обхода досок незачем.
  refreshWaits().catch(console.error);
  // Остаток подписок тоже живёт отдельно от экрана: он стоит над любым из них,
  // а держать экран ради чтения пары файлов незачем.
  refreshQuota().catch(console.error);
  // А вот список подписок экран ждёт: из него собрана кнопка запуска, и
  // пришедший позже он перерисовал бы кнопку под пальцем. Ждать тут дёшево,
  // ходит запрос один раз на загрузку страницы.
  await loadHarnesses();
  if (screenKey(route()) !== screen) return;
  renderSidebar(projects, rt.home ? null : current);
  document.getElementById("brand-note").textContent =
    projects.length + " " + plural(projects.length, "проект", "проекта", "проектов");
  // Раздела «Агенты» больше нет: сессии переехали в таб доски. Старый адрес
  // ведёт туда же вместе с набранным запросом, чтобы ссылки и память вкладки
  // не ломались от переезда.
  if (rt.agents && current) {
    const q = rt.q ? "/" + rt.q : "";
    goSame(current.name + "/sess" + q);
    return refresh();
  }
  if (rt.home) {
    headName("Проекты");
    markNav(rt);
    await renderHome(projects);
    return;
  }
  if (!current) {
    // Сюда доходит только пустой список от ответившего сервера: обрыв связи
    // разобран выше, а поздний ответ чужого экрана сюда не доходит вовсе.
    headName("Проектов нет");
    showError((body.errors || []).join("; ") || "в корнях конфига не нашлось ни одной доски docs/TASKS.md");
    return;
  }
  // Числа табов приезжают тем же ответом, что и список проектов: экран, на
  // котором открыт один таб, о соседних сам ничего не знает.
  const sects = current.sections || {};
  countsSet({
    tasks: Object.keys(sects).reduce((n, key) => n + (sects[key] || 0), 0),
    sess: (current.works || []).length,
    drafts: current.drafts || 0,
  });
  // Дорога назад стоит там, откуда есть куда возвращаться: экран задачи,
  // запись накопителя, документ и список LLD висят под доской, и с них уходят
  // одним нажатием. Сама доска дороги не носит ни в одном из своих табов
  // (задачи, сессии, накопитель, выдача поиска): все три это её разделы, и
  // «назад» вело бы с доски на неё же (замечание пользователя). Форма
  // заведения дороги тоже не носит, у неё свой выход рядом с записью. Доска
  // ниже ставит то же место со своей подсказкой.
  if (rt.id || rt.doc || rt.lldList) {
    headName(current.name, "", () => { goKeepingChat(current.name); });
  } else {
    headHere("Доска " + current.name, "");
  }
  if (rt.make) {
    // Форме заведения доска не нужна: лишний поход за ней стоил бы своего
    // подпроцесса taskctl на каждый фокус окна.
    // Вид заводимого стоит в адресе, и голый #проект/new это задача: выбор
    // делает выпадашка у кнопки заведения, а адрес без вида остаётся живым
    // входом для ссылки и закладки.
    const kind = rt.kind === "draft" ? "draft" : "task";
    markNav(rt);
    renderNew(current.name, kind);
    return;
  }
  if (rt.drafts) {
    // Накопителю доска тоже не нужна: он читается своей ручкой, и лишний поход
    // за доской стоил бы подпроцесса taskctl на каждый фокус окна.
    markNav(rt);
    await renderDrafts(current.name, current.works);
    return;
  }
  if (rt.sess) {
    // Списку сессий доска не нужна: работы приезжают тем же ответом, что и
    // список проектов, и второго похода на сервер таб не стоит.
    markNav(rt);
    renderSessions(current.name, current.works, rt.q || "");
    return;
  }
  if (rt.find) {
    // Выдаче доска не нужна: поиск живёт своей ручкой и сам берёт доску из
    // кэша сервера вместе с накопителем и архивом.
    markNav(rt);
    await renderFind(current.name, rt.q);
    return;
  }
  if (rt.draft && rt.id) {
    // Экрану записи доска тоже не нужна: идущий груминг виден среди живых
    // работ проекта, а исход разбора читает своей ручкой сервер.
    markNav(rt);
    if (rt.prepared) {
      await renderDraftPrepared(current.name, rt.id, rt.prepared);
      return;
    }
    await renderDraft(current.name, current.works, rt.id);
    return;
  }
  if (rt.doc) {
    // Документу доска не нужна: он читается своей ручкой.
    markNav(rt);
    await renderDoc(current.name, rt.path);
    return;
  }
  if (rt.lldList) {
    // Списку LLD доска тоже не нужна: раздел живёт своей ручкой.
    markNav(rt);
    await renderLld(current.name, rt.q);
    return;
  }
  if (rt.id) {
    // Экрану задачи доска не нужна: строку он читает своей ручкой, а живые
    // работы приезжают тем же ответом, что и список проектов. Поход за доской
    // стоил тут целого круга по сети и подпроцесса taskctl на каждый переход.
    markNav(rt);
    // Работы оседают для панели чата, которая рисуется следом и берёт их из
    // показанных: адрес записи цели разрешается в виток по живой оболочке, и
    // пустые работы оставляли панель на этом экране без чата вовсе.
    shownWorks = current.works || [];
    // Заказ отдаётся экрану только если он про тот же проект: имя из адреса и
    // выбранный проект расходятся, когда в адресе стоит незнакомая доска.
    await renderTask(current.name, current.works || [], rt.id,
      current.name === rt.proj ? pre : null);
    return;
  }
  const r = await api("/api/projects/" + encodeURIComponent(current.name) + "/board");
  if (!r.ok) {
    showError(r.body.error || ("доска не прочиталась (" + r.status + ")"));
    return;
  }
  const board = r.body.board || {};
  shownBoard = board;
  shownWorks = r.body.works || [];
  markNav(rt);
  if (rt.feed) {
    renderFeed(current.name);
    return;
  }
  // Путь доски и префикс ID строкой в шапке не стоят: имя файла с префиксом
  // человек читал каждый раз заново, отвечая на вопрос, которого не задавал
  // (замечание пользователя). Знание осталось подсказкой на самом названии
  // проекта: там его берут, когда надо.
  headHere("Доска " + current.name,
    "доска docs/TASKS.md" + (board.prefix ? ", префикс " + board.prefix : ""));
  // Круг заводится по данным, а не по перерисовке, и потому стоит он выше
  // отпечатка. Стоя ниже, круг обрывался на первом же заходе, который ничего
  // не менял: отпечаток совпадал, ответ уходил отсюда, перерисовки не было, а
  // следующий таймер заводила как раз она. Опрос жил ровно один заход, и доска
  // возвращалась к перечитыванию по фокусу окна.
  if (boardMoves(board, r.body.works || [])) watchRunning();
  // Данные те же, что и в прошлый заход: списка не касаемся вовсе. Строку
  // задачи двигает человек, а не время, и перебирать сотню строк каждые
  // три секунды (столько ходит круг у живой работы) незачем: перерисовка по
  // месту дёшева, но не бесплатна, а пока она идёт, список стоит под пальцем
  // (замечание пользователя про дёрганье при листании).
  const paintSign = boardPaintSign(board, r.body.works || []) + "|" + (r.body.stale || "");
  const groupsBox = document.getElementById("groups");
  if (boardPainted.screen === screen && boardPainted.sign === paintSign &&
    groupsBox && groupsBox.children.length) {
    return;
  }
  boardPainted = { screen, sign: paintSign };
  renderBoard(current.name, board, r.body.works || [], r.body.stale || "");
}

// Заголовок раздела в шапке: имя и подсказка ставятся одним заходом. Порознь
// подсказка переживала переход на соседний экран и висела там, объясняя чужое
// название.
// Куда ведёт название проекта в шапке. Обработчик садится на узел один раз, а
// не при каждой отрисовке: заголовок переживает переход, и вешать на него по
// слушателю на заход значило бы копить их сотнями.
let headGo = null;
document.getElementById("pname").addEventListener("click", () => {
  if (headGo) headGo();
});

// go это дорога с названия: с экрана внутри проекта шапка читается «Назад на
// доску», со стрелкой влево, и ведёт на доску проекта. Имя проекта из этих
// слов ушло, на его месте стоит ответ на вопрос, куда уведёт нажатие (просьба
// пользователя), а где человек находится, видно рядом: на широком экране
// текущий проект подсвечен в списке слева, на телефоне он выбран в списке той
// же шапки. Своей ссылки на доску экран задачи не носит, она стояла второй
// такой же строкой ниже (решение пользователя).
function headName(name, tip, go) {
  const node = document.getElementById("pname");
  headGo = go || null;
  if (go) {
    // Стрелка берётся из тех же значков разметки, что и остальные: рисовать её
    // рамками стилей выходило обрубком. Слова лежат своим узлом, потому что
    // черта дороги идёт под ними: протянутая на всю ссылку, она перечёркивала
    // бы стрелку.
    const back = icon("i-out");
    back.setAttribute("class", "hgoi");
    node.replaceChildren(back, el("span", "hgot", "Назад на доску"));
  } else {
    node.replaceChildren(document.createTextNode(name));
  }
  node.title = tip || "";
  node.className = go ? "hgo" : "";
  return node;
}

// Шапка самой доски: дороги на себя она не носит, «назад» вело бы с доски на
// неё же. Место названо теми же словами и тем же кеглем, что и ссылка, только
// без стрелки и без нажатия.
function headHere(name, tip) {
  const node = headName(name, tip);
  node.classList.add("hhere");
  return node;
}

function plural(n, one, few, many) {
  const m10 = n % 10, m100 = n % 100;
  if (m10 === 1 && m100 !== 11) return one;
  if (m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14)) return few;
  return many;
}

// Нижние вкладки телефона: главная ведёт на список проектов, доска на свой
// экран текущего проекта, открытый раздел подсвечен. Лента разделом не стоит,
// вход в неё это колокольчик в шапке, и открытая лента подсвечивает его.
// Значок чатов в шапке моргает рамкой, когда у открытой задачи идёт работа: на
// её форме своей кнопки чата нет, вход в разговор тут один, и след запуска
// человек ищет глазами именно здесь.
function markChatsLive(rt) {
  const btn = document.getElementById("chats");
  if (!btn) return;
  const lively = Boolean(rt.proj && rt.id) && taskLively(rt.proj, rt.id, shownWorks);
  btn.classList.toggle("chatlive", lively);
}

function markNav(rt) {
  markChatsLive(rt);
  // На самой главной логотип погашен: он никуда не ведёт, и подсветка по
  // наведению обещала бы переход, которого нет.
  for (const id of ["logo-side", "logo-top"]) {
    const logo = document.getElementById(id);
    logo.classList.toggle("here", Boolean(rt.home));
    logo.title = rt.home ? "Вы и так на главной" : "На главную";
  }
  // Легенда кружков живёт на главной: её рисует renderHome, а с остальных
  // экранов она убирается вместе с ними.
  if (!rt.home) document.getElementById("hlegend").replaceChildren();
  // Накопитель это таб доски, а не раздел: открытые черновики подсвечивают
  // «Доску», как её подсвечивает и экран записи. Список LLD и документ
  // подсвечивают её же: у списка горит свой таб полосы, у документа крошка
  // «LLD» ведёт обратно к списку.
  const on = rt.home ? "home" : rt.feed ? "feed"
    : rt.find ? "find" : rt.make ? "make" : "board";
  for (const [name, ids] of [["home", ["tab-home"]],
    ["board", ["tab-board"]],
    ["make", ["make-btn"]],
    ["feed", ["bell"]],
    ["find", ["find-btn"]]]) {
    for (const id of ids) {
      document.getElementById(id).classList.toggle("on", name === on);
    }
  }
}

// Вход в общий чат доски стоит в шапке рядом с лентой: разговор без задачи
// открывается той же панелью с пустой привязкой, своего экрана у него нет
// (LLD DK-430, решение 7).
document.getElementById("chats").addEventListener("click", () => {
  // Кнопка шапки открывает разговор и ничего к нему не привязывает. Прежде она
  // с экрана задачи открывала чат этой задачи, и другого способа открыть
  // обычный разговор с задачи не было вовсе: «по идее эта кнопка просто
  // открывает чат, для открытия чата задачи есть отдельная кнопка на ней же»
  // (замечание пользователя). Чат задачи так и остаётся за своей кнопкой в
  // командной панели задачи.
  // Живая память ведёт в последний разговор: на телефоне это дорога назад в
  // закрытый крестиком разговор (DK-1546), а пустая память открывает общий чат
  // доски, как и прежде. У открытой панели память всегда жива, и чтобы кнопка
  // при ней по-прежнему открывала общий чат, память читается только без хвоста
  // разговора в адресе.
  const rt = route();
  const last = rt.chat ? "" : chatLast();
  if (rt.proj) {
    openChat(last || CHAT_BOARD);
    return;
  }
  if (shownProject) location.hash = shownProject + "/chat/" + (last || CHAT_BOARD);
});

// Полка ждущих открывается своей кнопкой в шапке, рядом с колокольчиком: лента
// говорит, что случилось, а полка кто ждёт прямо сейчас, и своего экрана ей не
// нужно (DK-696).
document.getElementById("waits").addEventListener("click", (ev) => {
  ev.stopPropagation();
  waitShelfOpen(document.getElementById("waits"));
});

// Число на кнопке живёт своим кругом: заходы на экран бывают редкими, а вопрос
// приходит когда угодно, и узнавать о нём только при переходе значило бы
// молчать ровно тогда, когда человек и так сидит на одном экране.
pollEvery(WAIT_POLL, refreshWaits, true);

// Кнопка заведения в шапке спрашивает вид тем же меню, что плюс карточки
// проекта и плавающий плюс телефона. Прежде она вела прямо на форму задачи, и
// завести черновик с доски было нечем вовсе (замечание пользователя): дорога к
// нему оставалась одна, через накопитель.
document.getElementById("make-btn").addEventListener("click", (ev) => {
  ev.stopPropagation();
  const btn = document.getElementById("make-btn");
  const project = shownProject || route().proj;
  // Проекта нет вовсе (пустой конфиг, оборванная связь): заводить некуда, и
  // меню обещало бы форму, которой не откроется.
  if (project) makeMenuAt(btn, project, btn);
});

for (const [id, tail] of [["tab-board", ""], ["bell", "/feed"],
  ["find-btn", "/find/"]]) {
  document.getElementById(id).addEventListener("click", () => {
    // Имя проекта берётся то, что показано: на главной хэш пуст, и раздел без
    // имени увёл бы на "#/feed". Открытый разговор переезжает вместе с
    // переходом: лента уведомлений его больше не закрывает.
    goKeepingChat((shownProject || route().proj) + tail);
  });
}

// Переход на главную это логотип в левом верхнем углу: на ноутбуке он стоит
// вверху боковой колонки, на телефоне слева в шапке, кнопки «На главную» нет
// нигде. На телефоне то же место занимает и первая нижняя вкладка.
for (const id of ["logo-side", "logo-top", "tab-home"]) {
  document.getElementById(id).addEventListener("click", () => {
    // Пустой хэш это главная. Пустая строка оставила бы в адресе прежний "#x",
    // поэтому решётка ставится явно. Открытая панель переезжает вместе с
    // переходом, как и на всех остальных дорогах.
    const chat = route().chat;
    location.hash = chat ? "#/chat/" + chat : "#";
  });
}

// Боковая колонка сворачивается: нужна она редко, а место занимает всегда
// (замечание пользователя). Свёрнутая пропадает целиком, и её ширина достаётся
// доске и панели разговора, а помнится это между заходами тем же способом, что
// и ширина панели.
const SIDE_OFF_KEY = "devkit.side.off";

function sideFolded() {
  try {
    return localStorage.getItem(SIDE_OFF_KEY) === "1";
  } catch (err) {
    // Приватное окно запрещает хранилище: колонка тогда встречает развёрнутой,
    // а сворачивается и разворачивается по-прежнему.
    return false;
  }
}

// Показать колонку или убрать. Таблице тут же пересчитываются колонки: ширина
// экрана стала другой, и без пересчёта строка держала бы прежнюю раскладку до
// следующей перерисовки, как это было при тяге панели разговора.
function putSideFold(off) {
  const screen = document.getElementById("screen");
  if (screen) screen.classList.toggle("sideoff", off);
  const fold = document.getElementById("side-fold");
  if (fold) fold.setAttribute("aria-expanded", off ? "false" : "true");
  tblWidthsAll();
}

function foldSide(off) {
  try {
    localStorage.setItem(SIDE_OFF_KEY, off ? "1" : "0");
  } catch (err) {
    // Память недоступна: на этот заход колонка всё равно свернётся.
  }
  putSideFold(off);
}

for (const [id, off] of [["side-fold", true], ["side-show", false]]) {
  const btn = document.getElementById(id);
  if (btn) btn.addEventListener("click", () => { foldSide(off); });
}
putSideFold(sideFolded());

document.getElementById("logout").addEventListener("click", async () => {
  await fetch("/api/logout", { method: "POST" });
  location.href = "/login";
});

window.addEventListener("hashchange", () => {
  // Двинулся один хвост разговора, а экран тот же: перерисовывать под панелью
  // нечего, и полный обход тут был чистым ожиданием сети (замечание
  // пользователя про тормоза переключения и закрытия).
  if (chatOnlyMove(route())) {
    repaintChatOnly();
    return;
  }
  // Уход с экрана это отказ от черновика: он держит ровно ту задачу, которая
  // на экране.
  taskDraft.dirty = false;
  // Переход сразу после удачного запуска карточку ответа не снимает: флаг
  // одноразовый, а дальше уход с экрана снимает сказанное, как и раньше.
  if (keepResult) keepResult = false;
  else sayResult("");
  refresh().catch(console.error);
});
// Доска перечитывается по фокусу окна, как решил LLD: событийного источника
// у неё нет, а постоянный опрос ест батарею телефона.
window.addEventListener("focus", () => { refresh().catch(console.error); });
// Возврат на вкладку это тот же повод, а фокуса при нём бывает и нет: телефон
// гасит экран и будит его, вкладка уходит в фон и возвращается, и браузер
// отбивает это одним visibilitychange. Страница, пролежавшая в фоне, иначе
// показывает состояние часовой давности, и человек читает его как настоящее
// (живой случай приёмки DK-716, экран с телефона).
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible") refresh().catch(console.error);
});
// Место под таблицу меняется не одной перерисовкой: окно тянут за угол, экран
// поворачивают, панель разговора забирает половину ширины. Ширины при этом
// перекладываются на месте, без пересборки списка: числа лежат переменными
// корня, и поставить их заново дешевле, чем собрать строки. Колонка меню при
// новом размере окна перечитывает свою ширину из памяти: предел её считается
// от окна, и узкое окно сжимает колонку, растянутую на широком мониторе.
window.addEventListener("resize", () => putSideWidth(sideWidth()));
// Поле поиска в шапке живёт разметкой, а не сборкой экрана: шапка стоит над
// любым из них, и перерисовка доски поле не задевает.
wireFindField(document.getElementById("hq"), document.getElementById("hq-clear"));
// Хват панели разговора и её ширина живут той же разметкой: панель стоит над
// любым экраном, и запомненная ширина ставится до первой отрисовки, чтобы
// открытая по ссылке панель не прыгала с умолчания на своё.
putChatWidth(chatWidth());
wireChatGrab(document.getElementById("cgrab"));
putSideWidth(sideWidth());
wireSideGrab(document.getElementById("sgrab"));
wireFindKey();
wireNewKey();
// Блок квоты рисуется до первого ответа сервера: пустая рамка в подвале
// колонки читалась бы как «подписок нет». Ресурсы и их кольца живут той же
// жизнью, а опрос их стоит над всеми экранами: колонка не зависит от таба.
paintQuota();
paintResources();
pollEvery(RES_POLL, pollResources);
pollResources().catch(console.error);
// Разделы колонки сворачиваются и разворачиваются нажатием шапки, состояние
// читается из памяти до первой отрисовки, чтобы раздел не прыгал.
for (const name of ["projects", "res", "quota"]) {
  const head = document.getElementById(name + "-head");
  if (head) head.addEventListener("click", () => { foldSect(name, !sectFolded(name)); });
  putSectFold(name, sectFolded(name));
}
wireFlash();
// Последний открытый разговор возвращается сам: адрес без хвоста при
// запомненном диалоге дорисовывается им, и человек застаёт дашборд там же, где
// оставил (замечание 19). На телефоне дорисовки нет: панель закрывает экран
// целиком, и возвращённый разговор спрятал бы доску, ради которой страницу и
// открывали; дорогой назад остаются полоска возврата и кнопка шапки (DK-1546).
(() => {
  const last = chatLast();
  if (last && !route().chat && !narrowScreen()) {
    history.replaceState({ chat: last }, "", "#" + chatBase() + "/chat/" + last);
  }
})();
refresh().catch(console.error);

// Показанный состав и редакция сохраняются до явного подтверждения разбора.
function proposalDraft(shown, text = "", decisions = []) {
  return { shown: JSON.parse(JSON.stringify(shown)), text: String(text), decisions: JSON.parse(JSON.stringify(decisions)) };
}

function proposalAnswer(draft) {
  const shown = draft && draft.shown;
  if (!shown || shown.version !== 1 || !shown.tree || !shown.anchor || !Array.isArray(shown.sources)) throw new Error("Нет показанного вопроса");
  const sources = new Map(shown.sources.map((s) => [s.source, s]));
  if (sources.size !== shown.sources.length) throw new Error("Повтор источника");
  const used = new Set(), seen = new Set(), decisions = [];
  for (const d of draft.decisions || []) {
    const source = sources.get(d.source);
    const card = source && (source.proposals || []).find((p) => p.id === d.proposal && p.revision === d.revision);
    const key = JSON.stringify([d.source, d.proposal]);
    if (!card || seen.has(key) || d.action !== "accept") throw new Error("Карточка не показана или выбрана повторно");
    seen.add(key); used.add(d.source);
    const decision = { source: d.source, proposal: d.proposal, revision: d.revision, action: d.action };
    if (d.reason) decision.reason = d.reason;
    decisions.push(decision);
  }
  if (!decisions.length) throw new Error("Подтвердите разбор черновика");
  for (const source of shown.sources.filter((s) => used.has(s.source))) {
    if ((source.proposals || []).some((p) => !seen.has(JSON.stringify([source.source, p.id])))) {
      throw new Error("Подтверждается весь разбор черновика");
    }
    if (!source.revision) throw new Error("Покажите актуальный разбор черновика");
  }
  const snapshots = shown.sources.filter((s) => used.has(s.source)).map((s) => ({ source: s.source, digest: s.basis, revision: s.revision }));
  if (snapshots.some((s) => !s.digest)) throw new Error("Нет показанного снимка");
  return { anchor: shown.anchor, tree: shown.tree, snapshots, decisions };
}

function proposalComment(draft) {
  const shown = draft && draft.shown;
  if (!shown || shown.version !== 1 || !shown.tree || !shown.anchor || !Array.isArray(shown.sources) || !shown.sources.length) throw new Error("Нет показанного вопроса");
  return { mode: "comment", anchor: shown.anchor, tree: shown.tree,
    snapshots: shown.sources.map((s) => ({ source: s.source, digest: s.basis, revision: s.revision })), decisions: [] };
}

// Ссылки ведут на задачи, согласие относится ко всему разбору черновика.
function preparedFlat(shown) {
  const out = [];
  for (const source of shown.sources || []) {
    for (const p of source.proposals || []) {
      if (p.outcome === "add") out.push({ source: source.source, task: p, title: p.title || p.id });
    }
  }
  return out;
}

function preparedHasTaskLink(node, item) {
  const suffix = "/draft/" + item.source + "/prepared/" + item.task.id;
  return [...node.querySelectorAll("a")].some((link) => String(link.href || "").endsWith(suffix));
}

function preparedLineText(item, project) {
  return item.title + ": #" + project + "/draft/" + item.source + "/prepared/" + item.task.id;
}

function preparedPickWire(feed, pick, shown) {
  if (!shown || shown.version !== 1 || !Array.isArray(shown.sources)) return;
  if (!pick.proposalDraft || JSON.stringify(pick.proposalDraft.shown) !== JSON.stringify(shown)) {
    const defaults = shown.sources.flatMap((source) => source.revision ? source.proposals.map((p) =>
      ({ source: source.source, proposal: p.id, revision: p.revision, action: "accept" })) : []);
    pick.proposalDraft = proposalDraft(shown, "", defaults);
  }
  const draft = pick.proposalDraft;
  const flat = preparedFlat(shown);
  const project = String(shown.tree || "").split("/").filter(Boolean).pop();
  const head = askPickHeads(askCardSteps(pick.ask))[0] || "";
  let host = head ? askPickHost(feed, [head], "") : null;
  let lines = host ? preparedMatchLines(host, flat) : [];
  const shownText = host ? askPickText(host).replace(/\s+/g, " ") : "";
  const missingConclusion = shown.sources.some((source) => source.conclusion &&
    !shownText.includes(askPickText(mdRender(source.conclusion, project)).replace(/\s+/g, " ")));
  if (!host || lines.length !== flat.length || missingConclusion) {
    host = askPickFallback([preparedQuestionBlock(shown, project)], pick.ask);
    feed.append(host);
    lines = preparedMatchLines(host, flat);
    if (lines.length !== flat.length) return;
  } else {
    const meta = askPickMeta(pick.ask);
    if (!askPickText(host).includes(meta)) {
      const line = el("div", "askmeta");
      line.append(mdRender(meta, chatFeedAt()));
      (host.querySelector(".bb") || host).append(line);
    }
  }
  for (const one of lines) one.line.classList.add("casklit");
  for (const source of shown.sources) {
    const sourceLine = el("p", "casklit prepared-source");
    const mark = el("input", "caskpick");
    mark.type = "checkbox";
    mark.disabled = !source.revision || !(source.proposals || []).length;
    mark.setAttribute("aria-label", "Подтвердить разбор " + source.source);
    const selected = (source.proposals || []).every((p) => draft.decisions.some((d) =>
      d.source === source.source && d.proposal === p.id && d.revision === p.revision && d.action === "accept"));
    if (!selected || mark.disabled) draft.decisions = draft.decisions.filter((d) => d.source !== source.source);
    askPickMark(mark, selected && !mark.disabled);
    mark.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (mark.disabled) return;
      const on = !mark.classList.contains("on");
      pick.touched = true;
      askPickMark(mark, on);
      draft.decisions = draft.decisions.filter((d) => d.source !== source.source);
      if (on) draft.decisions.push(...source.proposals.map((p) =>
        ({ source: source.source, proposal: p.id, revision: p.revision, action: "accept" })));
      askPickSave(pick.addr, pick);
      askPickRender(pick);
    });
    sourceLine.append(mark, document.createTextNode("Подтвердить разбор " + source.source));
    if (mark.disabled) sourceLine.append(document.createTextNode(". Покажите актуальный разбор черновика."));
    (host.querySelector(".bb") || host).append(sourceLine);
  }
  askPickSave(pick.addr, pick);
}

function preparedQuestionBlock(shown, project) {
  const lines = ["Подготовил заключение разбора. Согласуй весь результат."];
  const flat = preparedFlat(shown);
  for (const source of shown.sources || []) {
    lines.push("Разбор " + source.source + ": #" + project + "/draft/" + source.source);
    if (source.conclusion) lines.push(source.conclusion);
    const conclusion = mdRender(source.conclusion || "", project);
    for (const item of flat.filter((item) => item.source === source.source)) {
      if (!preparedHasTaskLink(conclusion, item)) lines.push(preparedLineText(item, project));
    }
  }
  return { text: lines.join("\n\n"), options: [] };
}

// preparedMatchLines находит задачи по prepared-ссылке в составе разбора.
// Старые реплики распознаются также по заголовку с двоеточием; у свёрнутого
// абзаца может остаться только начало строки.
function preparedMatchLines(host, flat) {
  // Строка задачи бывает абзацем или пунктом списка, но выборка идёт двумя
  // звеньями порознь: селектор с перечислением не везде поддержан, и часть
  // экранов на нём молча теряет абзацы.
  const nodes = [...host.querySelectorAll("p"), ...host.querySelectorAll("li")];
  const used = new Set();
  const out = [];
  for (const item of flat) {
    const want = item.title + ":";
    for (const node of nodes) {
      if (used.has(node)) continue;
      const text = askPickText(node).replace(/\s+/g, " ").trim();
      if (!text.startsWith(want) && !preparedHasTaskLink(node, item)) continue;
      used.add(node);
      out.push({ line: node, item });
      break;
    }
  }
  return out;
}

function selectionIdentity(selection) {
  if (!selection) return "";
  return JSON.stringify({ task: selection.task, tree: selection.tree,
    questions: (selection.questions || []).map((q) => ({ fork:q.fork, snapshot:q.snapshot, ids:q.ids })) });
}

function sameSelection(a, b) {
  return Boolean(a && b && selectionIdentity(a) === selectionIdentity(b));
}

function proposalConfirmation({ proposal, text }) {
  return Boolean(proposal && proposal.mode !== "comment" && !String(text || "").trim());
}
