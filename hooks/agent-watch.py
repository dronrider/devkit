#!/usr/bin/env python3
"""Сторож фоновых работ devkit: сказать сессии, что её фоновая работа кончилась.

Фоновая работа отчитывается сессии уведомлением харнеса, и уведомление это
теряется. Сессия-диспетчер тогда считает отработавшего исполнителя живым,
задача стоит часами, а итог приходится собирать опросом агентов руками
(находка DK-519, отчёт по ревью DK-181). Сторож ведёт свой счёт запущенным
работам и на конце хода сдаёт сессии то, чего она не получила.

Разрядов работы два, и теряются они по-разному. Субагент кончается своим
событием, и сторожу остаётся свести его с транскриптом. У команды оболочки,
уведённой в фон, своего события нет вовсе: сессия, отдавшая в фон слияние,
ждала вести, которой некому прийти, и так за одну ночь встали две задачи на
последнем шаге (DK-571, находка DK-168 и DK-516). Конец такой команды виден
только перечнем работ сессии: команда была в перечне, а на конце хода её там
нет.

События и дела:

  запуск (ход делегирования с фоновым ответом, ход Bash с ID фоновой команды)
      запись в реестр: ID работы, разряд, чем названа, куда сложен отчёт
  сообщение завершённому субагенту (ход SendMessage)
      запись вернулась в running с временем возобновления: голова будит
      законченного исполнителя сообщением, и конвейер ждёт его конца, как
      ждёт запущенного, вместо трёх пустых проходов и гашения окна (DK-1415)
  конец субагента (SubagentStop)
      отметка в реестре и первая строка отчёта
  конец хода сессии (Stop)
      перечень работ: команды, которых в нём не стало, кончились, а команды,
      которых в реестре ещё нет, в него заводятся
      сдача: отработавшие работы, о которых сессия не узнала, уезжают ей
      решением block, и ход продолжается вместо сна

Сдача идёт только на конце хода, и это не экономия, а суть: пока сессия
работает, уведомление харнеса ещё может доехать само, и дублировать его незачем.
Ход, законченный при незабранном отчёте, это и есть та самая потеря, ради
которой сторож стоит.

Сторож отличает отработавшую работу от забранной по транскрипту сессии: весть
о конце фоновой работы едет к модели через очередь, и запись очереди с
`<task-id>` лежит в транскрипте рядом с самой репликой. Нет там ни того, ни
другого, значит сессия про работу не знает. Между концом субагента и записью
очереди проходит доля секунды, поэтому сторож пережидает свежий конец
(DEVKIT_AGENT_WATCH_GRACE, по умолчанию 5 секунд): весть, доехавшая на секунду
позже сдачи, стоила бы сессии лишнего хода.

Сторож ловит пропажу перечнем фоновых работ, который харнес кладёт в событие
конца хода. Субагент, которого сессия числит запущенным, а харнес в перечне уже
не называет, кончился молча: так выглядит работа, убитая перезапуском процесса.
Сторож говорит про такую отдельно, отчёта у неё нет. У команды оболочки тот же
перечень значит другое: пропав из него, команда просто кончилась, и код
возврата сторож читает из вести харнеса в транскрипте. Нет там вести, значит
сессия про конец не знает, и команда уезжает ей сдачей.

Команда, которая идёт, когда ход кончается, остаётся в журнале строкой
«ожидание»: разбудить сессию нечем, и умрёт такая команда вместе с ней. По этой
строке и разбирается потом, куда делась работа.

Реестр правится под замком: диспетчер поднимает исполнителей пачкой, ходы
инструмента идут разом, и два хука одной сессии пишут в один файл. Ожидание
вести харнеса при этом остаётся вне замка, иначе конец хода запирал бы реестр на
все пять секунд.

Синхронный субагент сторожу не интересен: он отчитывается ходом инструмента, и
сессии негде его терять. В реестр попадает только то, что запущено фоном, а
конец незнакомой работы сторож пропускает молча.

Тот же хук ставит этап задачи по спавну субагента (DK-911). По определению
агента ревьювер (review-*) кладёт «ревью», вычитка (proofread) «вычитку»,
исполнитель (exec-*) «разработку», а на записи, где последним этапом работы
стоит ревью, «доработку». Исполнитель на строке доски в Check ложится
«проверкой»: на такой строке прогоняют сценарий после выката (DK-1081). ID
задачи берётся из описания работы, из заказа DEVKIT_TASK либо из имени дерева
задачи. Этап несёт модель, определение и номер работы субагента, а
закрывается его концом. У фонового это SubagentStop, у синхронного конец
ставится сразу, задним числом по длительности хода. Диспетчеру о команде
записи помнить не надо. Запись лежит в ~/.devkit/runs, пишет её stagerun.py
тем же форматом, что internal/stage на go.

Режим один:
  agent-watch.py --hook [протокол]  событие читается со stdin и разбирается по
                                    имени протокола таблицей hookio.py (голый
                                    --hook это claude-code)

Переменные окружения:
  DEVKIT_AGENT_WATCH_OFF=1     не сторожить ничего: реестр не ведётся, сдачи нет
  DEVKIT_AGENT_WATCH_GRACE=..  сколько секунд ждать весть харнеса перед сдачей
  DEVKIT_AGENT_WATCH_DIR=..    свой каталог реестра (стенд, прогон проверки)

Реестр лежит по файлу на сессию в ~/.devkit/agents/<сессия>.json, журнал сдач
в ~/.devkit/agents.log. Жалоба «сессия проспала работу» разбирается по
журналу: в нём видно и разряд, и запуск, и конец, и сдачу с её причиной.
"""
import fcntl
import json
import os
import re
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hookio
import stagerun

sys.path.insert(0, os.path.join(os.path.dirname(os.path.realpath(__file__)), "..", "tools", "devkitctl"))
import taskstate

HOME_DIR = os.path.join(os.path.expanduser("~"), ".devkit")
LOG = os.path.join(HOME_DIR, "agents.log")

OFF_ENV = "DEVKIT_AGENT_WATCH_OFF"
GRACE_ENV = "DEVKIT_AGENT_WATCH_GRACE"
DIR_ENV = "DEVKIT_AGENT_WATCH_DIR"

# Сколько ждать весть харнеса, прежде чем считать её потерянной, и как часто
# перечитывать транскрипт, пока ждём.
GRACE = 5.0
POLL = 0.5
# Хвост транскрипта, по которому видно доставленную весть. Файл сессии растёт до
# десятков мегабайт, а весть о только что кончившейся работе лежит в самом
# конце: читать целиком незачем.
TAIL = 256 * 1024
# Первая строка отчёта, которую сторож несёт в сдаче.
TEXT_LIMIT = 300
# Запись реестра живёт сутки: работа, о которой за это время никто не вспомнил,
# сессии уже не нужна, а файл реестра не должен расти без края.
LIFETIME = 24 * 60 * 60

# Сколько раз и с какой паузой стучаться в замок реестра, прежде чем махнуть
# рукой: полсекунды ожидания на чужую короткую запись хватает с запасом.
LOCK_TRIES = 40
LOCK_PAUSE = 0.0125

RUNNING, DONE, LOST = "running", "done", "lost"
# Статус работы в перечне харнеса, значащий живую работу. Всё остальное
# (failed и что там ещё придёт) это конец, о котором надо сказать.
JOB_RUNNING = "running"
# Разряды работы, имена те же, что у харнеса в перечне работ сессии.
SUBAGENT_JOB = hookio.SUBAGENT_JOB
SHELL_JOB = hookio.SHELL_JOB
# Метка вести харнеса в транскрипте и код возврата в её тексте.
MARK = "<task-id>%s</task-id>"
CODE = re.compile(r"exit code (\d+)")


def off(env=None):
    env = os.environ if env is None else env
    return bool((env.get(OFF_ENV) or "").strip())


def grace(env=None):
    env = os.environ if env is None else env
    try:
        return max(0.0, float(env.get(GRACE_ENV)))
    except (TypeError, ValueError):
        return GRACE


def registry_dir(env=None):
    env = os.environ if env is None else env
    return (env.get(DIR_ENV) or "").strip() or os.path.join(stagerun.home_dir(env), ".devkit", "agents")


def log_path(env=None):
    """Куда писать журнал. Свой каталог реестра уводит туда и журнал: стенд не
    должен дописывать машинный файл, по которому разбирают живые жалобы."""
    env = os.environ if env is None else env
    own = (env.get(DIR_ENV) or "").strip()
    return os.path.join(own or os.path.join(stagerun.home_dir(env), ".devkit"), "agents.log")


def registry_path(session, env=None):
    # Имя сессии приходит от харнеса, а становится именем файла, поэтому от него
    # остаётся только то, что не уводит из каталога.
    name = "".join(c for c in (session or "") if c.isalnum() or c in "-_")
    return os.path.join(registry_dir(env), (name or "unknown") + ".json")


def short(text, limit=TEXT_LIMIT):
    text = " ".join((text or "").split())
    return text if len(text) <= limit else text[:limit] + "..."


def dashless(value):
    value = " ".join((value or "").split())
    return value or "-"


def log(session, job_id, event, text, env=None, job=SUBAGENT_JOB):
    """Строка машинного журнала. Формат именованный, как у уведомителя: жалоба
    разбирается по ключевым словам, а не по счёту полей. Разряд стоит своим
    полем: субагент и команда оболочки теряются по-разному, и разбирать их
    порознь надо прямо по журналу."""
    line = "%s сессия %s разряд %s работа %s событие %s текст «%s»\n" % (
        time.strftime("%Y-%m-%dT%H:%M:%S", time.localtime()),
        dashless(session)[:8], dashless(job), dashless(job_id),
        dashless(event), short(text, 200))
    hookio.append_capped(log_path(env), line)


def take_lock(path, tries=LOCK_TRIES, pause=LOCK_PAUSE, sleep=time.sleep):
    """Замок реестра сессии. Ходы инструмента идут пачкой (диспетчер поднимает
    исполнителей разом), и два хука одной сессии правят один файл: без замка
    запись про один запуск затирала бы запись про соседний. None значит, что
    замок занят дольше отведённого, и событие проходит мимо реестра: сторож не
    вправе терять ход сессии из-за своего файла."""
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        fd = os.open(path + ".lock", os.O_CREAT | os.O_RDWR, 0o644)
    except OSError:
        return None
    for _ in range(tries):
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            return fd
        except OSError:
            sleep(pause)
    try:
        os.close(fd)
    except OSError:
        pass
    return None


def drop_lock(fd):
    try:
        fcntl.flock(fd, fcntl.LOCK_UN)
        os.close(fd)
    except OSError:
        pass


def load_registry(path):
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return {}
    agents = data.get("agents") if isinstance(data, dict) else None
    return agents if isinstance(agents, dict) else {}


def save_registry(path, session, agents, now=None):
    """Реестр целиком. Пустой файл убирается: живой файл в каталоге значит
    сессию с незакрытыми работами, и по нему видно, за кем сторож смотрит."""
    now = time.time() if now is None else now
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        if not agents:
            if os.path.exists(path):
                os.remove(path)
            return
        tmp = path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump({"session": session, "updated": now, "agents": agents},
                      f, ensure_ascii=False)
        os.replace(tmp, path)
    except OSError:
        pass


def sweep(agents, now):
    """Реестр без протухших записей."""
    return dict((k, v) for k, v in agents.items()
                if isinstance(v, dict) and now - float(v.get("started") or 0) < LIFETIME)


def entry_of(job, kind, description, command, output, now, owner=""):
    return {"type": kind, "description": description, "command": command,
            "output": output, "started": now, "done": 0, "message": "",
            "state": RUNNING, "told": False, "warned": False, "job": job,
            "owner": owner}


BOARD = os.path.join("docs", "TASKS.md")

# Раздел доски, откуда задачу берут на проверку после выката. Заголовок несёт
# приписку про пользователя («Check (готово, ждёт проверки пользователем)»),
# поэтому сверяется начало, а не весь заголовок.
CHECK_SECTION = "Check"


def board_section(root, task):
    """Раздел доски, где стоит строка задачи. Доска читается напрямую, без
    taskctl: бинарей devkit в PATH может не быть, а молчаливая пропажа этапа
    из-за этого неотличима от штатной работы. Пустая строка значит, что доски
    нет либо строки задачи на ней не видно."""
    try:
        with open(os.path.join(root, BOARD), encoding="utf-8", errors="replace") as f:
            text = f.read()
    except OSError:
        return ""
    section = ""
    for ln in text.splitlines():
        if ln.startswith("## "):
            section = ln[3:].strip()
            continue
        if not ln.startswith("|") or ln.count("|") < 2:
            continue
        if ln.split("|")[1].strip() == task:
            return section
    return ""


# Определения субагентов и виды этапов по ним (DK-911). Остальные определения
# (Explore, general-purpose, свои) этапа не открывают: это подручные работы, а
# не деятельность над задачей.
def stage_kind(agent_type, last_work, section=""):
    """Вид этапа по определению субагента и разделу доски. Исполнителя на
    строке в Check подняли прогнать сценарий после выката, и это проверка, а не
    разработка (DK-1081): иначе ворота закрытия сверяли бы прогонявшего с ним
    же. Исполнитель на записи, где последним этапом работы стоит ревью либо
    доработка, чинит замечания: это доработка."""
    if agent_type.startswith("review-"):
        return stagerun.REVIEW
    if agent_type == "proofread":
        return stagerun.PROOF
    if agent_type.startswith("exec-"):
        if section.startswith(CHECK_SECTION):
            return stagerun.VERIFY
        if last_work and last_work["kind"] in (stagerun.REVIEW, stagerun.REWORK):
            return stagerun.REWORK
        return stagerun.DEV
    return ""


TASK_RE = re.compile(r"\b([A-Z]{2,10}-[0-9]{1,6})\b")
TREE_RE = re.compile(r"(?:^|-)([A-Za-z]{2,10}-[0-9]{1,6})$")


def task_of(event, env):
    """ID задачи для этапа: описание работы («Ревью DK-911»), заказ поднявшего
    сессию, имя дерева задачи. Не нашёлся, значит этапа нет: писать его на
    выдуманную задачу хуже, чем промолчать, а в журнале причина видна."""
    m = TASK_RE.search(event.description or "")
    if m:
        return m.group(1)
    ordered = (env.get("DEVKIT_TASK") or "").strip().upper()
    if TASK_RE.fullmatch(ordered):
        return ordered
    root = hookio.tree_root(event.cwd) or ""
    m = TREE_RE.search(os.path.basename(root.rstrip(os.sep)))
    return m.group(1).upper() if m else ""


def short_model(model):
    """Имя модели для записи: короткое из заказа диспетчера (opus, sonnet) как
    есть, а полный ID харнеса (claude-opus-4-1-20250805) сводится к семейству,
    иначе ворота закрытия не сверят его с именем из --by."""
    m = re.match(r"claude-([a-z]+)-\d", model or "")
    return m.group(1) if m else (model or "")


def transcript_model(transcript, tail=TAIL):
    """Модель из хвоста транскрипта субагента: последняя реплика ассистента с
    именем модели. По ней конец этапа дописывает исполнителя, когда спавн шёл
    без параметра model. Транскрипт сессии-родителя сюда не годится: субагент
    без параметра идёт на модели субагента харнеса, а не родителя, и чужое имя
    в записи прошло бы ворота закрытия тихо. Пусто, когда транскрипта нет или
    модели в нём не видно."""
    if not transcript:
        return ""
    try:
        with open(transcript, "rb") as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - tail))
            lines = f.read().decode("utf-8", "replace").split("\n")
    except OSError:
        return ""
    for ln in reversed(lines):
        if '"assistant"' not in ln:
            continue
        try:
            rec = json.loads(ln)
        except ValueError:
            continue
        if not isinstance(rec, dict) or rec.get("type") != "assistant":
            continue
        message = rec.get("message")
        model = message.get("model") if isinstance(message, dict) else ""
        if isinstance(model, str) and model and not model.startswith("<"):
            return model
    return ""


def stage_model(event):
    """Модель исполнителя для записи по спавну: из параметра спавна. Пусто
    значит, что исполнителя при открытии записать нечем: у фонового субагента
    её допишет конец этапа по транскрипту субагента, у синхронного запись
    остаётся без исполнителя, и ворота закрытия по ней отказывают."""
    return short_model(event.model)


def stage_note(event, model):
    """Текст записи этапа: модель через дробь с effort, как у вердикта pick, по
    нему ворота закрытия находят исполнителя (stage.Executor), дальше
    определение и номер работы. Без модели запись несёт одно определение, и
    ворота закрытия по такой записи отказывают."""
    effort = event.agent_type.rsplit("-", 1)[1] if "-" in event.agent_type else ""
    who = "субагент"
    if model:
        who += " " + model + ("/" + effort if effort else "")
    return "%s по определению %s, работа %s" % (who, event.agent_type, event.agent_id)


def stage_mark(event, env, now):
    """Этап по спавну субагента. Фоновый ложится живым и закрывается концом
    субагента, синхронный сразу закрытым: о нём хук узнаёт по концу хода
    инструмента, и начало считается назад по длительности. Возвращает запись
    для реестра (задача, корень, вид), по ней конец закроет этап. Провал
    записи (дом только на чтение, битый файл) хук не роняет: этап теряется
    строкой в журнале, а реестр и передача отчёта идут своим чередом."""
    task = task_of(event, env)
    if not task:
        log(event.session, event.agent_id, "этап", "задача не названа, этап не ставится", env)
        return None
    try:
        return stage_write(event, env, now, task)
    except (OSError, ValueError) as e:
        log(event.session, event.agent_id, "этап", "%s не записан: %s" % (task, e), env)
        return None


def stage_write(event, env, now, task, lock_timeout=30):
    home = stagerun.home_dir(env)
    root = stagerun.main_root(hookio.tree_root(event.cwd) or event.cwd)
    section = board_section(root, task)
    kind = stage_kind(event.agent_type, stagerun.last_work(home, root, task), section)
    if not kind:
        return None
    model = stage_model(event)
    if not model:
        log(event.session, event.agent_id, "этап",
            "%s %s: модель не названа параметром спавна, исполнитель в запись не лёг" % (kind, task), env)
    note = stage_note(event, model)
    mark = {"task": task, "root": root, "kind": kind, "started": now}
    if (kind in (stagerun.DEV, stagerun.REWORK, stagerun.REVIEW)
            and section.startswith("In progress") and not env.get("DEVKIT_TASK_LOCK_FROM")
            and not env.get("DEVKIT_GROOM_SOURCE")):
        stages = stagerun.load(stagerun.path(home, root, task))["stages"]
        existing = next((s for s in stages if s["work"] == event.agent_id), None)
        if existing:
            if event.kind != hookio.AGENT_LAUNCHED:
                return None
            mark["kind"] = existing["kind"]
            try:
                value = taskstate.read(home, root, task)
            except FileNotFoundError:
                value = {}
            mark["handoff"] = (value.get("handoff") or {}).get("work") == event.agent_id
            return mark
        round = 1 + sum(s["kind"] == kind for s in stages)
        harness = (env.get("DEVKIT_HARNESS") or "claude-code").strip()
        mark["handoff"] = taskstate.register_handoff(home, root, task, event.agent_id,
                                                      kind, round, harness, timeout=lock_timeout)
        if mark["handoff"]:
            log(event.session, event.agent_id, "передача",
                "%s %s, круг %d" % (task, kind, round), env)
    if event.kind == hookio.AGENT_RETURNED:
        start = now - max(0.0, event.duration)
        if mark.get("handoff"):
            taskstate.return_handoff(home, root, task, event.agent_id)
        stagerun.put(home, root, task, kind, note + ", " + stagerun.work_note(event.report, event.duration),
                     event.session, start, end=now, work=event.agent_id)
        log(event.session, event.agent_id, "этап", "%s %s, закрыт концом синхронного субагента" % (kind, task), env)
        return None
    stagerun.put(home, root, task, kind, note, event.session, now, work=event.agent_id)
    log(event.session, event.agent_id, "этап", "%s %s" % (kind, task), env)
    return mark


def stage_close(entry, session, work, env):
    """Сохраняет возврат и закрывает этап. Уже записанный конец годится для повтора."""
    mark = entry["stage"]
    home = stagerun.home_dir(env)
    root, task, kind = mark["root"], mark["task"], mark["kind"]
    done = entry["done"]
    seconds = max(0.0, done - float(mark.get("started") or done))
    extra = stagerun.work_note(entry.get("stage_done_report", entry["message"]), seconds)
    model = short_model(transcript_model(entry["stage_done_transcript"]))
    try:
        if mark.get("handoff") and taskstate.return_handoff(home, root, task, work, timeout=0):
            log(session, work, "передача", "%s вернулась" % task, env)
        if stagerun.close(home, root, task, kind, done, extra, work, model=model):
            log(session, work, "этап", "%s %s закрыт, %s" % (kind, task, extra), env)
            return True
        return any(s["end"] and s["kind"] == kind and s["work"] == work
                   for s in stagerun.load(stagerun.path(home, root, task))["stages"])
    except (OSError, ValueError) as e:
        log(session, work, "этап", "%s %s не закрыт: %s" % (kind, task, e), env)
        return False


def launched(agents, event, now):
    """Запись о запущенной работе. Ключ у неё это её собственный номер, номер
    фоновой команды у команды и agentId у субагента. Команда, уведённая в фон
    изнутри субагента, ложится своим ключом и запись субагента не трогает:
    раньше обе шли под номером субагента, команда затирала исполнителя, и
    оболочка конвейера считала живого исполнителя кончившимся (DK-966). Чей ход
    работу запустил, остаётся полем owner: по нему разбирается, откуда команда
    взялась."""
    agents[event.agent_id] = entry_of(event.job or SUBAGENT_JOB, event.agent_type,
                                      event.description, event.command, event.output, now,
                                      event.owner)
    return agents


def job_of(entry):
    """Разряд записи. Записи, сделанные до разряда команд, все до одной про
    субагентов."""
    return entry.get("job") or SUBAGENT_JOB


def named(entry):
    """Чем работа названа в журнале и в сдаче: командная строка у команды,
    данное человеком имя у субагента."""
    return entry.get("command") or entry.get("description") or ""


def finished(agents, event, now):
    """Отметка конца работы. Незнакомый ID это синхронный субагент: он отчитался
    ходом инструмента, и сторожить его незачем."""
    entry = agents.get(event.agent_id)
    if not isinstance(entry, dict):
        return None
    if entry.get("state") == DONE:
        return entry
    entry["state"] = DONE
    entry["done"] = now
    entry["message"] = short(event.message)
    if entry.get("stage_pending") or entry.get("stage"):
        entry["stage_done_transcript"] = event.agent_transcript
        turns = stagerun.TURNS_RE.search(event.message or "")
        entry["stage_done_report"] = turns.group(0) if turns else ""
    return entry


def recipient(agents, to):
    """Запись получателя сообщения по адресу из входа: точный номер работы либо
    номер внутри составного адреса («имя [номер]»), каким харнес разбирает имена.
    None значит, что адресован не нашей фоновой работе: чужая сессия и опечатка
    сторожа не касаются."""
    if not to:
        return None
    entry = agents.get(to)
    if isinstance(entry, dict):
        return (to, entry)
    for job_id, entry in agents.items():
        if job_id and isinstance(entry, dict) and job_id in to:
            return (job_id, entry)
    return None


def resumed(agents, event, now):
    """Возобновление завершённого субагента сообщением (DK-1415): голова будит
    законченного исполнителя SendMessage'ом, и запись обязана вернуться
    в running. Оставшись в done, она читается конвейером пустым реестром,
    три пустых прохода гасят окно вместе с живой работой. Сообщение
    работающему, ошибка отправки и незнакомый адрес ложного запуска
    не создают, повторное событие ничего не меняет: работа уже числится
    живой. Возвращаются номер и запись для журнала вызывающего."""
    if event.failed:
        return None
    found = recipient(agents, event.agent_id)
    if found is None:
        return None
    job_id, entry = found
    if entry.get("state") != DONE or job_of(entry) != SUBAGENT_JOB:
        return None
    entry["state"] = RUNNING
    entry["resumed"] = now
    entry["done"] = 0
    entry["message"] = ""
    # Сдача конца ставится заново: о первом завершении сессии уже знает,
    # а конец возобновлённой работы ей ещё скажут.
    entry["told"] = False
    entry["warned"] = False
    # Если первый конец ещё не записан, этап остаётся за следующим возвратом.
    if "stage_done_transcript" not in entry:
        entry.pop("stage", None)
    entry.pop("stage_done_transcript", None)
    entry.pop("stage_done_report", None)
    return job_id, entry


def notice(transcript, job_id, tail=TAIL):
    """Весть харнеса о конце работы из хвоста транскрипта. Весть едет через
    очередь, и запись очереди несёт `<task-id>` до того, как реплика доедет до
    модели: сторожу довольно любой из двух, обе значат весть в пути. Пустая
    строка значит, что вести там нет, и сессия про конец работы не знает.

    Транскрипта нет или он не читается: сдать лишний раз дешевле, чем
    промолчать про потерянный отчёт, поэтому нечитаемый файл это тоже пусто."""
    if not transcript or not job_id:
        return ""
    try:
        with open(transcript, "rb") as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - tail))
            text = f.read().decode("utf-8", "replace")
    except OSError:
        return ""
    at = text.find(MARK % job_id)
    if at < 0:
        return ""
    end = text.find("</task-notification>", at)
    return text[at:end if end >= 0 else len(text)]


def told_of(transcript, agent_id, tail=TAIL):
    """Знает ли сессия про конец работы."""
    return bool(notice(transcript, agent_id, tail))


def code_of(said):
    """Код возврата команды из вести харнеса. Пусто значит, что вести нет или
    код в ней не назван: у субагента его не бывает вовсе."""
    m = CODE.search(said or "")
    return m.group(1) if m else ""


def waited(transcript, pending, seconds, sleep=time.sleep):
    """Кто из работ дождался вести харнеса. Ожидание общее на всю пачку: пять
    субагентов, кончившихся разом, не должны складывать задержку конца хода,
    а срок у пачки один, самый длинный из остатков."""
    left = seconds
    pending = set(pending)
    delivered = set()
    while True:
        for agent_id in sorted(pending):
            if told_of(transcript, agent_id):
                delivered.add(agent_id)
        pending -= delivered
        if not pending or left <= 0:
            return delivered
        step = min(POLL, left)
        sleep(step)
        left -= step


def lost_of(agents, jobs):
    """Работы, кончившиеся молча: сессия числит их запущенными, а харнес в
    перечне фоновых работ уже не называет либо называет с отказом."""
    seen = dict((j.id, j) for j in jobs if j.kind == SUBAGENT_JOB)
    out = []
    for agent_id, entry in agents.items():
        if entry.get("state") != RUNNING or job_of(entry) != SUBAGENT_JOB:
            continue
        job = seen.get(agent_id)
        if job is None or job.status != JOB_RUNNING:
            entry["state"] = LOST
            out.append((agent_id, entry))
    return out


def stopped(job_id, jobs, kind):
    """Кончилась ли работа по перечню харнеса: работы там нет вовсе либо она
    названа с отказом."""
    for job in jobs:
        if job.kind == kind and job.id == job_id:
            return job.status != JOB_RUNNING
    return True


def shell_ends(agents, event, now):
    """Команды, которые харнес в перечне работ больше не числит. Своего события
    про конец команды у харнеса нет, и виден он только так: работа была в
    перечне, а на конце хода её там нет. Код возврата берётся из вести харнеса,
    и его отсутствие само по себе новость: значит, вести нет и сессия про конец
    команды не знает."""
    out = []
    for job_id, entry in agents.items():
        if job_of(entry) != SHELL_JOB or entry.get("state") != RUNNING:
            continue
        if not stopped(job_id, event.jobs, SHELL_JOB):
            continue
        entry["state"] = DONE
        entry["done"] = now
        entry["message"] = code_of(notice(event.transcript, job_id))
        out.append((job_id, entry))
    return out


def fresh_shells(agents, jobs, now):
    """Команды из перечня работ, которых в реестре ещё нет. Ход инструмента
    оболочки доходит до сторожа не на всякой машине: раскладка, положенная до
    разряда команд, зовёт сторожа одним инструментом делегирования, а перечень
    конца хода приходит всегда. Через него же попадают в счёт команды, начатые
    до того, как сторож встал в настройки."""
    out = []
    for job in jobs:
        if job.kind != SHELL_JOB or job.status != JOB_RUNNING or job.id in agents:
            continue
        agents[job.id] = entry_of(SHELL_JOB, "", job.description, job.command, "", now)
        out.append((job.id, agents[job.id]))
    return out


def live_shells(agents):
    """Команды, которые идут, а ход кончается. Разбудить сессию их концу нечем,
    и умрут они вместе с ней, поэтому сторож называет их в журнале, пока они
    ещё живы."""
    return [(job_id, entry) for job_id, entry in agents.items()
            if job_of(entry) == SHELL_JOB and entry.get("state") == RUNNING
            and not entry.get("warned")]


def done_word(entry):
    """Как назвать работу в сдаче: роль и данное ей имя."""
    name = entry.get("description") or ""
    role = entry.get("type") or "субагент"
    return "«%s» (%s)" % (name, role) if name else role


def shell_line(job_id, entry):
    """Строка сдачи про команду. Кода возврата в ней может и не быть: он
    приходит той же вестью харнеса, которая до сессии не дошла."""
    code = entry.get("message") or ""
    code = ", код возврата %s" % code if code else ""
    return ("фоновая команда «%s» (ID %s) кончилась%s, а весть о ней до сессии не дошла: "
            "харнес больше не числит её среди работ сессии"
            % (short(named(entry), 120), job_id, code))


def report_line(job_id, entry):
    if job_of(entry) == SHELL_JOB:
        return shell_line(job_id, entry)
    where = entry.get("output") or ""
    tail = ", отчёт лежит в %s" % where if where else ""
    if entry.get("state") == LOST:
        return ("фоновый субагент %s (ID %s) кончился молча: харнес больше не числит его среди "
                "работ сессии, а отчёта не прислал%s" % (done_word(entry), job_id, tail))
    said = entry.get("message") or ""
    said = ", первая строка отчёта: «%s»" % said if said else ""
    return ("фоновый субагент %s (ID %s) отработал, а весть о нём до сессии не дошла%s%s"
            % (done_word(entry), job_id, tail, said))


def handover(lines):
    """Текст сдачи. Сессия читает его вместо сна, поэтому в нём сказано и что
    случилось, и что с этим делать."""
    body = "\n".join("- %s" % line for line in lines)
    return ("Сторож фоновых работ devkit: работа кончилась, а сессия про это не узнала.\n"
            "%s\n"
            "Считать такую работу идущей нельзя: забери её итог (отчёт субагента из его файла, "
            "вывод команды из файла её вывода) и продолжай работу. Второй раз сторож про эти "
            "работы не скажет." % body)


def blocked(text, stream=None):
    """Канал сдачи: решение block на конце хода. Харнес отдаёт текст модели и
    продолжает ход вместо того, чтобы уснуть."""
    out = sys.stdout if stream is None else stream
    json.dump({"decision": "block", "reason": text}, out, ensure_ascii=False)
    out.write("\n")


def update(path, session, change, now, sleep=time.sleep):
    """Правка реестра под замком: change правит словарь записей и возвращает,
    что сказать дальше. None значит, что замок не дался и правка пропущена."""
    fd = take_lock(path, sleep=sleep)
    if fd is None:
        return None
    try:
        agents = sweep(load_registry(path), now)
        out = change(agents)
        save_registry(path, session, agents, now)
        return out
    finally:
        drop_lock(fd)


def handover_lines(agents, event, delivered, env, now):
    """Что сдать сессии, и заодно отметки в реестре. Концы команд и пропажи
    считаются заново, по перечню работ из события: реестр за время ожидания
    вести мог уехать."""
    lines = []
    for job_id, entry in fresh_shells(agents, event.jobs, now):
        log(event.session, job_id, "запуск", named(entry), env, SHELL_JOB)
    for job_id, entry in shell_ends(agents, event, now):
        code = entry.get("message") or "неизвестен"
        log(event.session, job_id, "конец", "%s, код возврата %s" % (named(entry), code),
            env, SHELL_JOB)
    for agent_id, entry in lost_of(agents, event.jobs):
        entry["told"] = True
        lines.append(report_line(agent_id, entry))
        log(event.session, agent_id, "пропажа", entry.get("description") or "", env)
    for job_id, entry in sorted(agents.items(), key=lambda kv: kv[1].get("done") or 0):
        if entry.get("state") != DONE or entry.get("told"):
            continue
        entry["told"] = True
        if job_id in delivered:
            log(event.session, job_id, "весть", "уведомление харнеса дошло само",
                env, job_of(entry))
            continue
        lines.append(report_line(job_id, entry))
        log(event.session, job_id, "сдача", entry.get("message") or "", env, job_of(entry))
    for job_id, entry in live_shells(agents):
        entry["warned"] = True
        log(event.session, job_id, "ожидание",
            "%s: ход кончился, команда идёт, и вместе с сессией она умрёт" % named(entry),
            env, SHELL_JOB)
    return lines


def register_launch(path, event, env, now, sleep):
    subagent = event.job == SUBAGENT_JOB
    pending = None
    if subagent:
        keys = ("DEVKIT_HARNESS", "DEVKIT_TASK_LOCK_FROM", "DEVKIT_GROOM_SOURCE")
        pending = {"cwd": event.cwd, "model": event.model, "task": task_of(event, env),
                   "context": {key: env.get(key, "") for key in keys}}

    def add(agents):
        entry = agents.get(event.agent_id)
        if subagent and isinstance(entry, dict):
            return entry
        launched(agents, event, now)
        entry = agents[event.agent_id]
        if subagent:
            entry["stage_pending"] = pending
        return entry

    entry = update(path, event.session, add, now, sleep)
    if entry is not None:
        attach_launch_stage(path, event.session, event.agent_id, entry, env, now, sleep)
    return entry is not None


def take_stage_lock(path, home, root, task, tries, sleep):
    stage_file = os.path.basename(stagerun.path(home, root, task))
    return take_lock(os.path.join(os.path.dirname(path), stage_file), tries=tries, sleep=sleep)


def attach_launch_stage(path, session, work, entry, env, now, sleep, tries=LOCK_TRIES):
    pending = entry.get("stage_pending")
    if not isinstance(pending, dict):
        return
    launch = hookio.Agent(hookio.AGENT_LAUNCHED, session, pending["cwd"], "", work, "",
                          SUBAGENT_JOB, entry["type"], entry["description"], "", "", "", (), False,
                          model=pending["model"])
    task = pending.get("task")
    if task is None:
        task = task_of(launch, env)
    launch_env = dict(env, **pending.get("context", {}))
    stage_lock = None
    if task:
        home = stagerun.home_dir(env)
        root = stagerun.main_root(hookio.tree_root(launch.cwd) or launch.cwd)
        stage_lock = take_stage_lock(path, home, root, task, tries, sleep)
        if stage_lock is None:
            return
    try:
        current = load_registry(path).get(work)
        if not isinstance(current, dict) or current.get("stage_pending") != pending:
            return
        try:
            mark = None
            if task:
                lock_timeout = 0 if tries == 1 else 30
                mark = stage_write(launch, launch_env, current["started"], task, lock_timeout)
            else:
                log(session, work, "этап", "задача не названа, этап не ставится", env)
        except (OSError, ValueError) as e:
            log(session, work, "этап", "%s не записан: %s" % (task, e), env)
            return

        def attach(agents):
            entry = agents.get(work)
            if not isinstance(entry, dict) or entry.get("stage_pending") != pending:
                return None
            entry.pop("stage_pending")
            if mark:
                entry["stage"] = mark
            else:
                entry.pop("stage_done_transcript", None)
                entry.pop("stage_done_report", None)
            return entry

        attached = update(path, session, attach, now, sleep)
    finally:
        if stage_lock is not None:
            drop_lock(stage_lock)
    if attached and "stage_done_transcript" in attached:
        finish_attached_stage(path, session, work, attached, env, now, sleep)


def finish_attached_stage(path, session, work, entry, env, now, sleep):
    mark = entry.get("stage")
    if not isinstance(mark, dict):
        return
    lock = take_stage_lock(path, stagerun.home_dir(env), mark["root"], mark["task"], 1, sleep)
    if lock is None:
        return
    try:
        current = load_registry(path).get(work)
        if (not current or current.get("state") != DONE or current.get("stage") != mark
                or "stage_done_transcript" not in current):
            return
        if not stage_close(current, session, work, env):
            return

        def forget(agents):
            entry = agents.get(work)
            if entry and entry.get("state") == DONE and entry.get("done") == current["done"]:
                entry.pop("stage_done_transcript", None)
                entry.pop("stage_done_report", None)

        update(path, session, forget, now, sleep)
    finally:
        drop_lock(lock)


def recover_stages(path, session, agents, env, now, sleep):
    for work, entry in agents.items():
        if entry.get("state") != DONE:
            continue
        if entry.get("stage_pending"):
            attach_launch_stage(path, session, work, entry, env, now, sleep, tries=1)
        elif "stage_done_transcript" in entry:
            finish_attached_stage(path, session, work, entry, env, now, sleep)


def recover_tick(home, now):
    """Повторяет незаписанный возврат по тику, даже если диспетчер закрыл чат."""
    if off():
        return
    env = dict(os.environ, HOME=os.fspath(home))
    directory = registry_dir(env)
    try:
        names = os.listdir(directory)
    except FileNotFoundError:
        return
    for name in names:
        if not name.endswith(".json"):
            continue
        path = os.path.join(directory, name)
        recover_stages(path, name[:-5], sweep(load_registry(path), now), env, now, time.sleep)


def handle(event, env=None, now=None, sleep=time.sleep, stream=None):
    """Одно событие: реестр обновлён, сдача напечатана, если было что сдавать."""
    env = os.environ if env is None else env
    now = time.time() if now is None else now
    path = registry_path(event.session, env)
    if event.kind == hookio.AGENT_RETURNED:
        if event.agent_id:
            stage_mark(event, env, now)
        return 0
    if event.kind == hookio.AGENT_LAUNCHED:
        if not event.agent_id:
            return 0

        if register_launch(path, event, env, now, sleep):
            what = event.command or event.description
            if event.owner:
                what = "%s, запущено субагентом %s" % (what, event.owner)
            log(event.session, event.agent_id, "запуск", what, env,
                event.job or SUBAGENT_JOB)
        return 0
    if event.kind == hookio.SUBAGENT_DONE:
        entry = update(path, event.session, lambda a: finished(a, event, now), now, sleep)
        if entry is not None:
            log(event.session, event.agent_id, "конец", entry["message"], env)
            recover_stages(path, event.session, {event.agent_id: entry}, env, now, sleep)
        return 0
    if event.kind == hookio.MESSAGE_SENT:
        back = update(path, event.session, lambda a: resumed(a, event, now), now, sleep)
        if back is not None:
            log(event.session, back[0], "запуск",
                "возобновление сообщением: %s" % (short(event.description) or "-"), env)
        return 0
    if event.kind != hookio.TURN_DONE or event.active:
        # Сторож пропускает ход, продолженный стоп-хуком: второй заход закрутил
        # бы сессию в цикле, а сказанное в первый раз уже сказано.
        return 0
    stored = load_registry(path)
    agents = sweep(stored, now)
    recover_stages(path, event.session, agents, env, now, sleep)
    fresh = [j for j in event.jobs if j.kind == SHELL_JOB and j.status == JOB_RUNNING
             and j.id not in agents]
    if not agents and not fresh:
        if stored:
            # Протухшие записи уехали, и реестр надо переписать даже тогда,
            # когда сдавать нечего: иначе файл сессии живёт вечно.
            update(path, event.session, lambda a: None, now, sleep)
        return 0
    # Весть харнеса пережидается до замка: держать реестр запертым пять секунд
    # значило бы ронять правки соседних ходов той же сессии.
    left = {}
    for job_id, entry in agents.items():
        if entry.get("told"):
            continue
        if entry.get("state") == DONE:
            left[job_id] = grace(env) - max(0.0, now - float(entry.get("done") or 0))
        elif (entry.get("state") == RUNNING and job_of(entry) == SHELL_JOB
              and stopped(job_id, event.jobs, SHELL_JOB)):
            # Конец команды виден только тем, что харнес перестал её называть, а
            # весть о нём ещё в пути: сроку тут столько же, сколько свежему
            # концу субагента.
            left[job_id] = grace(env)
    delivered = waited(event.transcript, left, max(left.values()), sleep) if left else set()
    lines = update(path, event.session,
                   lambda a: handover_lines(a, event, delivered, env, now), now, sleep)
    if not lines:
        return 0
    blocked(handover(lines), stream)
    return 0


def run_hook(protocol, env=None, now=None, sleep=time.sleep, stream=None):
    if off(env):
        return 0
    event = hookio.agent_event(protocol)
    if event is None or not event.session:
        # Чужое событие и событие без ID сессии сторожу не годятся: реестр
        # ведётся по сессии, а ронять чужую работу из-за своего журнала нельзя.
        return 0
    try:
        return handle(event, env, now, sleep, stream)
    except OSError:
        return 0


def main(argv):
    if not argv or argv[0] != "--hook":
        sys.stderr.write(__doc__)
        return 2
    try:
        return run_hook(hookio.protocol(argv[1:]))
    except hookio.Unknown as e:
        sys.stderr.write("agent-watch: %s\n" % e)
        return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
