#!/usr/bin/env python3
"""Самопроверка оболочки конвейера task-run.py. Головы играет стаб вместо
клиента, доску стаб вместо taskctl: настоящих сессий тут не поднимается ни
одной, как и в самопроверке цикла цели. Каждый стенд это свой временный корень
со своей обвязкой .devkit и своим HOME, чтобы журнал утилит и уведомитель
писали в него. Оба стаба написаны на python и живут только во временной
директории теста: файлами репозитория они не становятся, как и любая другая
фикстура, изображающая чужую программу.
"""
import glob
import importlib
import importlib.util
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import unittest.mock
from datetime import datetime

HERE = os.path.dirname(os.path.abspath(__file__))
RUN = os.path.join(HERE, "task-run.py")
DEVKITCTL = os.path.normpath(os.path.join(HERE, "..", "..", "..", "tools", "devkitctl"))

sys.path.insert(0, HERE)
task_run = importlib.import_module("task-run")
sys.path.insert(0, DEVKITCTL)
import loadmark  # noqa: E402
# Заказ головы, поднятой лежащей репликой, тем же началом, каким его собирает
# лестница (taskhead.ReplyOrder).
REPLY = task_run.REPLY_ORDER + "DK-1: её подаст подхват этим же ходом"

# Стаб доски: печатает строку задачи тем же форматом, каким её печатает taskctl
# («DK-1 в in-progress»), а секцию читает из файла стенда. Строке в check он
# печатает третьей строкой пометку про очередь выката и вид приёмки, ровно тем
# форматом, каким её собирает checkMarkLabel: «код слит, вид mixed, строка не
# двигалась 0 дней». Вид приходит стенду хвостом секции («check-user»).
TASKCTL_STUB = r'''#!/usr/bin/env python3
import os
import sys

if sys.argv[1:3] == ["file", "tail"] and os.environ.get("DEVKIT_TEST_REAL_TASKCTL"):
    binary = os.environ["DEVKIT_TEST_REAL_TASKCTL"]
    os.execv(binary, [binary] + sys.argv[1:])
state = os.environ["DEVKIT_TEST_STATE"]
with open(state, encoding="utf-8") as f:
    sect = f.read().strip()
if sys.argv[1:2] != ["show"]:
    sys.exit(0)
tail = ""
if sect.startswith("check-"):
    sect, kind = "check", sect.split("-", 1)[1]
    # Отметку прогона taskctl называет словами (DK-947): «+smoke» в хвосте
    # секции стенда значит, что она стоит.
    smoke = "без отметки smoke"
    if kind.endswith("+smoke"):
        kind, smoke = kind[:-len("+smoke")], "smoke прогнан"
    tail = "  код слит, вид %s, %s, строка не двигалась 0 дней" % (kind, smoke)
sys.stdout.write("%s в %s\n" % (sys.argv[2], sect))
sys.stdout.write("| %s | строка | task | P2 | 10 | S | file |\n" % sys.argv[2])
if tail:
    sys.stdout.write(tail + "\n")
'''

# Стаб головы: играет очередную строку сценария и записывает заказ, с которым
# его подняли. Строки сценария: «работа» ничего не делает, «закрой» уводит
# строку в архив, «паркуй» в blocked, «падение» выходит ненулевым кодом,
# «вопрос» кладёт признак ожидания .ask, «переживаемый шаг» оставляет живой
# долгий шаг с меткой cmdout. Сценарий кончился, значит повторяется
# последняя строка: голова, которая не двигает строку, так и не двигает её до
# конца.
CLAUDE_STUB = r'''#!/usr/bin/env python3
import json
import os
import subprocess
import sys
import time

# Пары, по которым тест смотрит окружение поднятой головы: чужое наследство
# агентской сессии и каталог конфигурации чужой подписки, а признак hidden
# чистка трогать не должна: его подъёмщик ставит нарочно.
WATCHED = ("CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION", "CLAUDECODE",
           "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_PID", "AI_AGENT",
           "CLAUDE_CONFIG_DIR", "DEVKIT_HIDDEN")

state = os.environ["DEVKIT_TEST_STATE"]
calls = os.environ["DEVKIT_TEST_CALLS"]
plan = os.environ["DEVKIT_TEST_PLAN"].split("|")
order = sys.argv[sys.argv.index("-p") + 1] if "-p" in sys.argv else ""


def wait_mark(kind, target="", secs=3, note="жду соседа"):
    """Отметка машинного ожидания за `agentctl wait`: запись на задачу теми же
    полями, какими её кладёт утилита (tools/agentctl/wait.go). На стенде утилиты
    нет, а оболочка читает именно её след."""
    stamp = "%Y-%m-%dT%H:%M:%S"
    now = time.time()
    body = {"task": "DK-1", "session": os.environ["DEVKIT_TEST_SID"], "kind": kind,
            "target": target, "since": time.strftime(stamp, time.localtime(now)),
            "until": time.strftime(stamp, time.localtime(now + secs)), "note": note}
    dirp = os.environ["DEVKIT_WAIT_DIR"]
    os.makedirs(dirp, exist_ok=True)
    with open(os.path.join(dirp, "DK-1.json"), "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)
with open(os.path.join(os.environ["HOME"], "headless"), "w", encoding="utf-8") as f:
    f.write(os.environ.get("DEVKIT_HEADLESS", ""))
with open(os.path.join(os.environ["HOME"], "окружение"), "w", encoding="utf-8") as f:
    f.write("\n".join("%s=%s" % (k, os.environ.get(k, "")) for k in WATCHED) + "\n")
with open(calls, "a", encoding="utf-8") as f:
    f.write(order + "\n")
# Полная команда подъёма: по ней тест видит флаги клиента, модель яруса
# например, а не один заказ прохода.
with open(calls + ".argv", "a", encoding="utf-8") as f:
    f.write(" ".join(sys.argv[1:]) + "\n")
n = 0
with open(calls, encoding="utf-8") as f:
    n = len([l for l in f if l.strip() != ""])
step = plan[min(n, len(plan)) - 1]
if step == "закрой":
    open(state, "w", encoding="utf-8").write("архиве\n")
elif step == "паркуй":
    open(state, "w", encoding="utf-8").write("blocked\n")
elif step == "падение":
    sys.exit(1)
elif step == "ожидание":
    wait_mark("срок")
elif step == "вопрос":
    # Признак ожидания вопроса, каким его кладёт taskctl ask. Парковка тут
    # ответила отказом (строка не в работе), и признак лежит один.
    d = os.path.join(os.environ["HOME"], ".devkit", "chat")
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "task-DK-1.ask"), "w", encoding="utf-8") as f:
        f.write("-\nзадача DK-1\n")
elif step == "переживаемый шаг":
    # Долгий шаг конвейера переживает выход головы (DK-722). Голова кладёт
    # метку cmdout и кончает ход сразу, а живой потомок живёт срок
    # DEVKIT_TEST_STEP_LAP и умирает. Слово режима шага едет аргументом shell,
    # и опознаёт потомка по нему же та же оболочка конвейера. Гибель потомка
    # вместе с головой это и есть баг задачи, стенд играет живой след шага, а
    # файлы итога не пишет: их пишет свой прогон cmdout. Голова ждёт, пока
    # потомок доедет до exec, по слову режима в командной строке, а не паузой:
    # между spawn и exec строка ещё чужая, и оболочка в эту щель шаг не
    # опознала бы.
    base = os.path.join(os.environ["HOME"], ".devkit", "cmdout")
    d = os.path.join(base, "20261030T151203-shipctl")
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "cmd"), "w", encoding="utf-8") as f:
        f.write("shipctl merge DK-1\n")
    lap = os.environ.get("DEVKIT_TEST_STEP_LAP") or "1"
    child = subprocess.Popen(["/bin/sh", "-c", 'sleep "$1"; : # --detach-run',
                              "шаг", lap])
    with open(os.path.join(d, "pid"), "w", encoding="utf-8") as f:
        f.write("%d\n" % child.pid)
    until = time.time() + 10
    while time.time() < until:
        p = subprocess.run(["ps", "-o", "command=", "-p", str(child.pid)],
                           capture_output=True, text=True)
        if "--detach-run" in p.stdout:
            break
        time.sleep(0.05)
'''


# Стаб tmux: живое окно отвечает на has-session нулём, мёртвое единицей, а
# send-keys складывает нажатия в файл входа, как настоящий tmux складывает их в
# терминал панели. Литерал копится в буфере, Enter отправляет накопленное
# строкой: тем же порядком подаёт реплику дашборд.
TMUX_STUB = r'''#!/usr/bin/env python3
import os
import sys

args = sys.argv[1:]
inbox = os.environ["DEVKIT_TEST_INBOX"]
if args[:1] == ["has-session"]:
    sys.exit(0 if os.environ.get("DEVKIT_TEST_TMUX") == "живая" else 1)
if args[:1] == ["send-keys"]:
    if "-l" in args:
        with open(inbox + ".buf", "a", encoding="utf-8") as f:
            f.write(args[args.index("-l") + 1])
    else:
        body = ""
        if os.path.exists(inbox + ".buf"):
            with open(inbox + ".buf", encoding="utf-8") as f:
                body = f.read()
            os.remove(inbox + ".buf")
        with open(inbox, "a", encoding="utf-8") as f:
            f.write(body + "\n")
sys.exit(0)
'''

# Стаб живой головы: интерактивный клиент, который между заказами не выходит.
# Первый заказ приходит последним аргументом, следующие строками файла входа,
# куда их складывает стаб tmux. Отметки хода клиент пишет за хук turn-mark.py,
# а запись реестра чатов за SessionStart-хук: на стенде хуков харнеса нет, а
# оболочка читает именно их следы.
LIVE_STUB = r'''#!/usr/bin/env python3
import json
import os
import subprocess
import sys
import time

# Пары, по которым тест смотрит окружение поднятой головы: чужое наследство
# агентской сессии и каталог конфигурации чужой подписки, а признак hidden
# чистка трогать не должна: его подъёмщик ставит нарочно.
WATCHED = ("CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION", "CLAUDECODE",
           "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_PID", "AI_AGENT",
           "CLAUDE_CONFIG_DIR", "DEVKIT_HIDDEN")

home = os.environ["HOME"]
state = os.environ["DEVKIT_TEST_STATE"]
calls = os.environ["DEVKIT_TEST_CALLS"]
plan = os.environ["DEVKIT_TEST_PLAN"].split("|")
inbox = os.environ["DEVKIT_TEST_INBOX"]
sid = os.environ["DEVKIT_TEST_SID"]
devkit = os.path.join(home, ".devkit")
# Ротация поднимает в окне вторую жизнь клиента, и адрес новой сессии обязан
# отличаться от прежнего: строка журнала ротации называет оба, а совпадающие
# адреса сделали бы её пустой. Второй адрес стаб берёт по своей же записи в
# реестре: запись первого процесса уже лежит в журнале.
if os.path.isfile(os.path.join(devkit, "sessions.log")):
    with open(os.path.join(devkit, "sessions.log"), encoding="utf-8") as f:
        lived = sum(1 for l in f if ("tmux " + os.environ.get("DEVKIT_TMUX", "-") + " ") in l)
    if lived:
        sid = os.environ.get("DEVKIT_TEST_SID2") or sid
os.makedirs(devkit, exist_ok=True)
turns = os.environ.get("DEVKIT_TURN_MARK_LOG") or os.path.join(devkit, "turns.log")
agents = os.environ.get("DEVKIT_AGENT_WATCH_DIR") or os.path.join(devkit, "agents")
stamp = "%Y-%m-%dT%H:%M:%S"


def mark(word, why="-", shift=0):
    """Отметка хода за хук turn-mark.py. Сдвиг двигает время события в строке:
    два вопроса, разнесённые по времени, стенд разыгрывает временем журнала, а
    не сном на столько же секунд."""
    when = time.strftime(stamp, time.localtime(time.time() + shift))
    with open(turns, "a", encoding="utf-8") as f:
        f.write("%s сессия %s ход %s повод %s дерево %s\n"
                % (when, sid[:8], word, why, home))


def note(why):
    """Строка журнала уведомителя, тем же форматом, каким её пишет hooks/notify.py.
    На стенде хука нет, а оболочка читает именно его след."""
    with open(os.path.join(devkit, "notify.log"), "a", encoding="utf-8") as f:
        f.write("%s сессия %s повод %s уровень громкий бэкенд стенд цель - "
                "задача DK-1 проект p код возврата: 0\n"
                % (time.strftime(stamp), sid[:8], why))


def watch(state):
    """Реестр субагентов сессии за сторожа hooks/agent-watch.py: одна работа,
    живая или конченная. Каталог тот же, каким его подменяет стенд обоим,
    сторожу и оболочке."""
    os.makedirs(agents, exist_ok=True)
    now = time.time()
    body = {"session": sid, "updated": now,
            "agents": {"a1": {"type": "exec-high", "description": "работа",
                              "output": "", "started": now, "done": 0,
                              "state": state, "told": False}}}
    with open(os.path.join(agents, sid + ".json"), "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)


def shell(state):
    """Реестр той же сессии с фоновой командой оболочки: разряд shell, командная
    строка вместо имени. Пишет такую запись тот же сторож, и живёт она рядом с
    записями субагентов."""
    os.makedirs(agents, exist_ok=True)
    now = time.time()
    body = {"session": sid, "updated": now,
            "agents": {"b1": {"type": "", "description": "слияние", "job": "shell",
                              "command": "shipctl merge DK-1", "output": "",
                              "started": now, "done": 0, "state": state, "told": False}}}
    with open(os.path.join(agents, sid + ".json"), "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)


def both(state):
    """Реестр с фоновой командой и субагентом разом: стоп конвейера застал
    оба хвоста, и каждый обязан получить свою запись."""
    os.makedirs(agents, exist_ok=True)
    now = time.time()
    body = {"session": sid, "updated": now,
            "agents": {
                "b1": {"type": "", "description": "слияние", "job": "shell",
                       "command": "shipctl merge DK-1", "output": "",
                       "started": now, "done": 0, "state": state, "told": False},
                "a1": {"type": "exec-high", "description": "работа",
                       "output": "", "started": now, "done": 0,
                       "state": state, "told": False}}}
    with open(os.path.join(agents, sid + ".json"), "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)


def wait_mark(kind, target="", secs=3, note="жду соседа"):
    """Отметка машинного ожидания за `agentctl wait`: запись на задачу теми же
    полями, какими её кладёт утилита (tools/agentctl/wait.go). На стенде утилиты
    нет, а оболочка читает именно её след."""
    now = time.time()
    body = {"task": "DK-1", "session": sid, "kind": kind, "target": target,
            "since": time.strftime(stamp, time.localtime(now)),
            "until": time.strftime(stamp, time.localtime(now + secs)), "note": note}
    dirp = os.environ["DEVKIT_WAIT_DIR"]
    os.makedirs(dirp, exist_ok=True)
    with open(os.path.join(dirp, "DK-1.json"), "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)


def hits(word):
    """Сколько раз слово встретилось в журнале утилит проекта. Стенд ждёт по
    признаку, строке оболочки, а не паузой: пауза под нагрузкой кончается
    раньше работы."""
    path = os.path.join(devkit, "log")
    if not os.path.isfile(path):
        return 0
    with open(path, encoding="utf-8") as f:
        return len([l for l in f if word in l])


def crowd(count):
    """Отметки чужих сессий машины. Журнал общий на всех, и своих строк в нём
    меньшинство."""
    with open(turns, "a", encoding="utf-8") as f:
        for i in range(count):
            f.write("%s сессия ffff%04d ход кончен повод - дерево /tmp/чужое\n"
                    % (time.strftime(stamp), i))


with open(os.path.join(devkit, "sessions.log"), "a", encoding="utf-8") as f:
    f.write("%s сессия %s задача DK-1 проект p дерево %s транскрипт - "
            "источник заказ повод startup tmux %s родитель -\n"
            % (time.strftime(stamp), sid, home, os.environ.get("DEVKIT_TMUX", "-")))
with open(os.path.join(home, "headless"), "w", encoding="utf-8") as f:
    f.write(os.environ.get("DEVKIT_HEADLESS", ""))
with open(os.path.join(home, "окружение"), "w", encoding="utf-8") as f:
    f.write("\n".join("%s=%s" % (k, os.environ.get(k, "")) for k in WATCHED) + "\n")
if "ротация" in plan:
    # Журнал был полон чужими сессиями ещё до нашей: рез его подрезает до
    # последних пятисот строк, и без этого запаса своя отметка уехала бы вместе
    # с чужими.
    crowd(800)

# Окно второй жизни не видит ввода первой: у нового окна свой пустой вход,
# а строки прежней остаются лежать в общем файле стенда. Своё место во входе
# стаб берёт по размеру файла на старте, иначе ротация дала бы новой голове
# чужой остовор заказом.
at = os.path.getsize(inbox) if os.path.exists(inbox) else 0
order = sys.argv[-1]
# Первый заказ живой головы приходит аргументом и отмечается хуком как всякий
# ход. Стенду «немого старта» отметку отключает DEVKIT_TEST_NO_START: сессия
# поднялась, а хука отметки хода в её настройках нет (DK-1454).
argv_live = os.environ.get("DEVKIT_TEST_NO_START", "") == ""
while True:
    with open(calls, "a", encoding="utf-8") as f:
        f.write(order + "\n")
    # Заказ хвоста ротации голова узнаёт по началу строки, той же, какой его
    # собирает оболочка. Сводка дописывается файлом, как просит заказ, а ход
    # завершается обычной отметкой ниже. Без пути хвоста в окружении заказ
    # играется как обычный: так стенд разводит ротацию состоявшуюся и
    # отложенную.
    rotate_order = os.environ.get("DEVKIT_TEST_ROTATE_ORDER") or ""
    tail = os.environ.get("DEVKIT_TEST_TAIL") or ""
    if rotate_order and tail and order.startswith(rotate_order):
        with open(tail, "w", encoding="utf-8") as f:
            f.write("хвост: что сделано, что дальше, что выяснено\n")
    with open(os.path.join(home, "pids"), "a", encoding="utf-8") as f:
        f.write("%d\n" % os.getpid())
    # Шаг сценария считается по числу отработанных заказов, а не по счётчику
    # процесса: печатная череда поднимает на каждый заказ свой процесс, и
    # сценарий обязан идти одинаково у обеих голов.
    with open(calls, encoding="utf-8") as f:
        n = len([l for l in f if l.strip()])
    step = plan[min(n, len(plan)) - 1]
    seen = 0
    if argv_live:
        # Первый заказ своей жизни окна приходит аргументом, а не строкой окна,
        # и ход по нему хук отмечает так же, как всякий другой: «начат» тут
        # есть. Жизней у окна бывает две: вторую поднимает ротация.
        mark("начат")
        argv_live = False
    if step == "закрой":
        open(state, "w", encoding="utf-8").write("архиве\n")
    elif step == "паркуй":
        open(state, "w", encoding="utf-8").write("blocked\n")
    elif step == "паркуй с субагентом":
        # Голова запарковала строку и тем же ходом ушла в другую задачу окна,
        # оставив живого субагента: конец хода застал парковку с работой
        # (DK-898).
        open(state, "w", encoding="utf-8").write("blocked\n")
        watch("running")
        seen = hits("при живой работе")
    elif step == "паркуй с командой":
        # То же самое с фоновой командой оболочки вместо субагента.
        open(state, "w", encoding="utf-8").write("blocked\n")
        shell("running")
        seen = hits("при живой работе")
    elif step == "падение":
        sys.exit(1)
    elif step == "субагенты":
        # Голова раздала работу фоновым субагентам и кончила ход, ничего не
        # сдвинув. Реестр сторожа при этом держит живую работу.
        watch("running")
        seen = hits("живых субагентах")
    elif step == "фоновая команда":
        # Голова запустила фоновую команду оболочки и кончила ход, ничего не
        # сдвинув. Реестр сторожа при этом держит живую команду.
        shell("running")
        seen = hits("живой фоновой команде")
    elif step == "хвосты и закрой":
        # Стоп конвейера застал живые хвосты: фоновую команду, субагента и
        # отложенную реплику во входе чата. Задача уходит в архив, а хвосты
        # остаются живыми до самого стопа: так их гасил штатный стоп DK-796.
        both("running")
        open(state, "w", encoding="utf-8").write("архиве\n")
    elif step == "вопрос":
        mark("ждёт", "permission_prompt")
        time.sleep(0.3)
    elif step == "долгий вопрос":
        # Стоящий вопрос дольше срока тишины: подтверждённое ожидание человека
        # зависанием не объявляется, и окно за него не снимается (DK-1454).
        mark("ждёт", "permission_prompt")
        time.sleep(2.5)
    elif step == "немой вопрос":
        # Сессия поднята до того, как хук отметки хода лёг в настройки харнеса:
        # вопрос разрешения есть, отметки нет ни одной. Так простоял конвейер
        # DK-724.
        note("permission_prompt")
        time.sleep(0.3)
    elif step == "два вопроса":
        # Два разных вопроса одной причины подряд. Второй пришёл через полминуты
        # после первого, и человеку надо знать про оба.
        mark("ждёт", "permission_prompt")
        mark("ждёт", "permission_prompt", shift=30)
        time.sleep(0.3)
    elif step == "вопрос дважды":
        # Один вопрос обоими каналами разом.
        mark("ждёт", "permission_prompt")
        note("permission_prompt")
        time.sleep(0.3)
    elif step == "ожидание":
        # Ход кончился ожиданием машинного события: слияние отбито грязной
        # доской соседа, и голова ждёт его коммита (DK-893).
        wait_mark("срок")
    elif step == "ожидание события":
        # То же ожидание, но с условием, которое сбывается раньше срока:
        # оболочка обязана вернуться к работе по событию, а не отстоять срок.
        signal = os.path.join(home, "событие")
        wait_mark("есть", signal, secs=60)
        subprocess.Popen([sys.executable, "-c",
                          "import sys,time;time.sleep(0.5);"
                          "open(sys.argv[1],'w',encoding='utf-8').write('пришло')",
                          signal])
    elif step == "молчит":
        time.sleep(3)
    elif step == "ротация":
        # Чужие сессии дописали в общий журнал ещё сотню строк, и хук подрезал
        # его до последних пятисот, как это делает hookio.append_capped. Своя
        # прочитанная отметка осталась в оставленном хвосте, а файл усох вдвое.
        crowd(100)
        with open(turns, encoding="utf-8") as f:
            tail = [l for l in f.readlines() if l.strip()][-500:]
        with open(turns, "w", encoding="utf-8") as f:
            f.writelines(tail)
        time.sleep(1)
    elif step == "потеря":
        # Журнал отметок пропал целиком: снят руками, стёрт уборкой дома. Сон
        # дольше двух окон тишины стенда: окно должно успеть сняться раньше
        # отметки конца, которой взяться из пустого журнала неоткуда.
        if os.path.exists(turns):
            os.remove(turns)
        time.sleep(3)
    elif step == "фон":
        subprocess.Popen([sys.executable, "-c",
                          "import sys,time;time.sleep(1);"
                          "open(sys.argv[1],'w',encoding='utf-8').write('готово')",
                          os.path.join(home, "фон")])
    elif step == "ждать фон":
        # Долгий шаг доживает до конца внутри живого хода. Ждём его признаком,
        # готовым файлом, а не паузой между заказами: пауза под нагрузкой
        # кончается раньше работы.
        until = time.time() + 20
        while time.time() < until and not os.path.exists(os.path.join(home, "фон")):
            time.sleep(0.05)
    # Заказ, пришедший до конца хода, это заказ поверх идущей работы. Живая
    # голова такого не видит, а оболочка, поверившая старой отметке, шлёт его
    # именно так.
    if os.path.exists(inbox) and os.path.getsize(inbox) > at:
        with open(os.path.join(home, "поверх"), "a", encoding="utf-8") as f:
            f.write(order + "\n")
    mark("кончен")
    if step == "субагенты":
        # Заказа на этот проход оболочка подать не должна: голову будит конец
        # субагента. Ждём её строку об этом, потом играем сам конец работы,
        # ход по его вести и обычный конец хода. Работа при этом идёт дольше
        # двух окон тишины: срок задаёт DEVKIT_TEST_WORK_LAP, и без него конец
        # приходит сразу. DEVKIT_TEST_WORK_WAKE=0 отличает беззвучный конец
        # работы: реестр закрывается, а отметок хода нет (DK-1463).
        until = time.time() + 10
        while time.time() < until and hits("живых субагентах") <= seen:
            time.sleep(0.05)
        lap = float(os.environ.get("DEVKIT_TEST_WORK_LAP") or 0)
        if lap:
            time.sleep(lap)
        watch("done")
        gap = float(os.environ.get("DEVKIT_TEST_WORK_SECOND_GAP") or 0)
        if gap:
            # Работа вернулась из другого окна сессии позже своего конца и
            # позже зова тишины. Второй её срок задаёт
            # DEVKIT_TEST_WORK_SECOND_LAP, и конца второго голова отметкой
            # тоже не ждёт (DK-1463, замечание ревью).
            time.sleep(gap)
            watch("running")
            lap2 = float(os.environ.get("DEVKIT_TEST_WORK_SECOND_LAP") or 0)
            if lap2:
                time.sleep(lap2)
            watch("done")
        if os.environ.get("DEVKIT_TEST_WORK_WAKE", "1") != "0":
            mark("начат")
            mark("кончен")
        elif os.environ.get("DEVKIT_TEST_WORK_STRAY", "") == "1":
            # Голова ответила уведомлению о конце работы репликой без хука
            # начала: конец хода без парного «начат» (DK-1693).
            mark("кончен")
    if step == "фоновая команда":
        # Заказа на этот проход оболочка подать не должна: ход головы поднимает
        # конец команды. Ждём её строку об этом, потом играем сам конец
        # команды, ход по её вести и обычный конец хода. Команда при этом идёт
        # дольше двух окон тишины тем же сроком DEVKIT_TEST_WORK_LAP.
        until = time.time() + 10
        while time.time() < until and hits("живой фоновой команде") <= seen:
            time.sleep(0.05)
        lap = float(os.environ.get("DEVKIT_TEST_WORK_LAP") or 0)
        if lap:
            time.sleep(lap)
        shell("done")
        if os.environ.get("DEVKIT_TEST_WORK_WAKE", "1") != "0":
            mark("начат")
            mark("кончен")
        elif os.environ.get("DEVKIT_TEST_WORK_STRAY", "") == "1":
            mark("кончен")
    if step in ("паркуй с субагентом", "паркуй с командой"):
        # Заказа на этот проход оболочка подать не должна: парковка при живой
        # работе передаёт окно сторожу (DK-898), и конец работы поднимает ход
        # сам. Дальше заказа не будет вовсе: конвейер по запаркованной кончен,
        # и окно кончается выходом головы, оставшейся без ввода; срок того
        # выхода стенд сокращает DEVKIT_TEST_IDLE_QUIT.
        until = time.time() + 10
        while time.time() < until and hits("при живой работе") <= seen:
            time.sleep(0.05)
        lap = float(os.environ.get("DEVKIT_TEST_WORK_LAP") or 0)
        if lap:
            time.sleep(lap)
        if step == "паркуй с субагентом":
            watch("done")
        else:
            shell("done")
        if os.environ.get("DEVKIT_TEST_WORK_WAKE", "1") != "0":
            mark("начат")
            mark("кончен")
    if step == "лишний конец":
        # Стоп-хук сторожа фоновых работ пожаловался на непрочитанный отчёт,
        # голова ответила второй репликой, и ход кончился ещё раз: на один
        # «начат» две отметки конца (DK-966).
        mark("кончен")
    if step == "чужой":
        # Реплика человека, поданная панелью в это же окно: ход начался не по
        # заказу оболочки и кончился сам. Отметки пишутся подряд, без сна: сон
        # тут гонка, и под нагрузкой оболочка успевала послать свой заказ
        # раньше, чем появлялась отметка о чужом ходе.
        mark("начат")
        mark("кончен")
    # Заказа нет и нет: живой голове его подают клавиатурой окна, а печатная
    # череда ждёт выхода процесса, и висеть в ней вечно клиент не должен.
    until = time.time() + float(os.environ.get("DEVKIT_TEST_IDLE_QUIT") or 10)
    while time.time() < until:
        if os.path.exists(inbox):
            with open(inbox, encoding="utf-8") as f:
                f.seek(at)
                got = [l for l in f.read().split("\n") if l.strip()]
                at = f.tell()
            if got:
                order = got[-1]
                if os.environ.get("DEVKIT_TEST_ORDER_SILENT", "") == "1":
                    # Голова заказа не услышала: молчит и отметок не пишет, а
                    # окна тишины после заказа считает уже оболочка (DK-1693).
                    continue
                mark("начат")
                break
        time.sleep(0.05)
    else:
        # Заказа так и не пришло. Живой голове его подают клавиатурой окна, и
        # молчание тут значит, что оболочка её потеряла: след виден тесту, а не
        # только кодом возврата.
        with open(os.path.join(home, "простой"), "a", encoding="utf-8") as f:
            f.write(order + "\n")
        sys.exit(0)
'''


SID = "5a750327-a8b5-4d2f-9aab-46cf862d2c47"
# Адрес второй жизни окна: ротация поднимает свежую сессию, и у неё свой ID.
SID2 = "6b861438-b9c6-4e30-9bbc-57d0973e3581"


# Стаб agentctl для ротации (DK-662): мерку контекста и строку журнала играет
# теми же строками, какими отвечает живая утилита. Вердикт считается
# подставленным счётчиком DEVKIT_CONTEXT_TOKENS против предела из
# DEVKIT_TEST_ROTATE_LIMIT, а перевод числа в вердикт уже покрыт своими
# тестами go: здесь проверяется договор оболочки с утилитой, а не арифметика.
ROTATE_STUB = r'''#!/usr/bin/env python3
import os
import sys

args = sys.argv[1:]
with open(os.environ["DEVKIT_TEST_ROTATE_CALLS"], "a", encoding="utf-8") as f:
    f.write(" ".join(args) + "\n")
if args[:2] == ["harness", "--json"]:
    sys.stdout.write((os.environ.get("DEVKIT_TEST_HARNESS_JSON") or "{}") + "\n")
    sys.exit(0)
if args[:1] == ["rotate"] and "--mark" in args:
    sys.exit(0)
if args[:1] == ["rotate"] and "--session" in args:
    raw_limit = os.environ.get("DEVKIT_TEST_ROTATE_LIMIT") or ""
    try:
        tokens = int(os.environ.get("DEVKIT_CONTEXT_TOKENS") or "0")
        limit = int(raw_limit) if raw_limit else 0
    except ValueError:
        sys.exit(2)
    # Без предела из окружения вердикт всегда «под»: счётчик стенда считается
    # неподставленным, и проходы идут как шли.
    over = bool(limit) and tokens > limit
    sys.stdout.write("rotate: %d\nстенд\ncontext: %d\nverdict: %s\n"
                     "(счётчик стенда DEVKIT_CONTEXT_TOKENS)\n"
                     % (limit, tokens, "over" if over else "under"))
    sys.exit(0)
sys.stderr.write("стаб не знает команды: %s\n" % " ".join(args))
sys.exit(2)
'''


def write_stub(path, body):
    with open(path, "w", encoding="utf-8") as f:
        f.write(body)
    os.chmod(path, 0o755)


class Stand:
    """Временный корень со стабами, доской в файле и своим HOME."""

    def __init__(self, sect="in-progress", plan="работа", live=False, pause="0",
                 mute="8"):
        self.root = tempfile.mkdtemp(prefix="task-run-")
        self.bin = os.path.join(self.root, "bin")
        os.makedirs(self.bin)
        os.makedirs(os.path.join(self.root, ".devkit"))
        self.state = os.path.join(self.root, "sect")
        self.calls = os.path.join(self.root, "calls")
        self.inbox = os.path.join(self.root, "inbox")
        with open(self.state, "w", encoding="utf-8") as f:
            f.write(sect + "\n")
        open(self.calls, "w", encoding="utf-8").close()
        write_stub(os.path.join(self.bin, "taskctl"), TASKCTL_STUB)
        write_stub(os.path.join(self.bin, "claude-stub"), CLAUDE_STUB)
        write_stub(os.path.join(self.bin, "claude-live"), LIVE_STUB)
        write_stub(os.path.join(self.bin, "tmux"), TMUX_STUB)
        write_stub(os.path.join(self.bin, "agentctl"), ROTATE_STUB)
        self.rotate_log = os.path.join(self.root, "rotate-calls")
        # Хвост ротации задачи стенда: живая голова пишет его по заказу.
        self.tail = os.path.join(self.root, ".devkit", "task-DK-1.tail")
        self.plan = plan
        self.live = live
        self.pause = pause
        self.mute = mute

    def env(self):
        return {
            "PATH": self.bin + os.pathsep + os.environ.get("PATH", ""),
            "HOME": self.root,
            "DEVKIT_TEST_STATE": self.state,
            "DEVKIT_TEST_CALLS": self.calls,
            "DEVKIT_TEST_PLAN": self.plan,
            "DEVKIT_TEST_INBOX": self.inbox,
            "DEVKIT_TEST_SID": SID,
            "DEVKIT_TEST_SID2": SID2,
            # Ротация (DK-662): стаб agentctl пишет свои вызовы отдельно от
            # заказов головы, живой стаб узнаёт заказ хвоста по началу строки,
            # а предел вердикта стенд задаёт сам, не подражая числу утилиты.
            "DEVKIT_TEST_ROTATE_CALLS": self.rotate_log,
            "DEVKIT_TEST_ROTATE_ORDER": task_run.ROTATE_ORDER,
            # Окно живой головы: стаб tmux отвечает про него has-session, и без
            # этого слова оболочка идёт печатной чередой, как шла.
            "DEVKIT_TEST_TMUX": "живая" if self.live else "нет",
            "DEVKIT_TASK_PASS_PAUSE": self.pause,
            "DEVKIT_TASK_WATCH_STEP": "0",
            # Ожидание переживающего шага (DK-722) тоже не должно стоять свои
            # пять секунд на стенде: проверяется поведение, а не срок. Ноль
            # значит короткий шаг цикла у самой оболочки.
            "DEVKIT_TASK_SURVIVOR_STEP": "0",
            # Срок ожидания записи реестра стенд не подрезает. Ждёт оболочка по
            # признаку, появлению записи, и короткий срок под нагрузкой истекал
            # раньше, чем стаб успевал завестись: заказы дальше первого тогда
            # подавать некому, и тест падал на соседях по прогону.
            "DEVKIT_TASK_MUTE": self.mute,
            "DEVKIT_TMUX": "task-DK-1",
            # Реестр субагентов уводится в корень стенда обоим, стабу за
            # сторожа и оболочке: машинный реестр живых сессий тут ни при чём.
            "DEVKIT_AGENT_WATCH_DIR": os.path.join(self.root, "agents"),
            # Каталог отметок ожидания уводится в корень стенда обоим, стабу за
            # agentctl wait и оболочке: машинный каталог тут ни при чём.
            "DEVKIT_WAIT_DIR": os.path.join(self.root, "waits"),
            # Метку печатного режима ставит дашборд, и живая голова обязана
            # снять её с клиента: с нею рубеж синхронности отбивает фоновый ход.
            "DEVKIT_HEADLESS": "дашборд",
            # Уведомитель на стенде молчит: звать человека к синтетической
            # задаче незачем, а канал его проверяется своей самопроверкой.
            "DEVKIT_NOTIFY_OFF": "1",
        }

    def run(self, *args, extra=None):
        argv = [sys.executable, RUN, "DK-1", "-C", self.root] + list(args)
        # Печатную череду гоняет печатный стаб: он выходит концом прохода, а
        # живой между заказами не выходит вовсе.
        head = "claude-live" if self.live and "--headless" not in args else "claude-stub"
        argv += ["--", os.path.join(self.bin, head)]
        env = self.env()
        env.update(extra or {})
        return subprocess.run(argv, capture_output=True, text=True, env=env)

    def why(self, got):
        """Слова к провалу прогона. Голый код возврата не говорит ничего:
        живая голова пишет свой ход в журнал утилит, а стаб оставляет след
        простоя, когда заказа так и не дождался."""
        return "код %d, простой %s, журнал:\n%s" % (
            got.returncode, self.lines("простой"), "\n".join(self.journal()))

    def lines(self, name):
        path = os.path.join(self.root, name)
        if not os.path.isfile(path):
            return []
        with open(path, encoding="utf-8") as f:
            return [l.rstrip("\n") for l in f if l.strip() != ""]

    def reply(self, text, sid=""):
        """Реплика во входе чата задачи, той же строкой, какую пишет панель.
        Названный sid делает её адресной: такая написана живому окну, а не
        задаче."""
        d = os.path.join(self.root, ".devkit", "chat")
        os.makedirs(d, exist_ok=True)
        addr = (", сессии %s" % sid) if sid else ""
        with open(os.path.join(d, "task-DK-1.in"), "a", encoding="utf-8") as f:
            f.write("2026-09-26 21:41%s, из дашборда: %s\n" % (addr, text))

    def orders(self):
        with open(self.calls, encoding="utf-8") as f:
            return [l.rstrip("\n") for l in f if l.strip() != ""]

    def rotate_calls(self):
        """Вызовы стаба agentctl: мерки контекста и строки журнала ротации.
        Пустой список значит и пустой файл: оболочка утилиту не звала."""
        try:
            with open(self.rotate_log, encoding="utf-8") as f:
                return [l.rstrip("\n") for l in f if l.strip() != ""]
        except OSError:
            return []

    def journal(self):
        path = os.path.join(self.root, ".devkit", "log")
        if not os.path.isfile(path):
            return []
        with open(path, encoding="utf-8") as f:
            return [l.rstrip("\n") for l in f if l.strip() != ""]

    def task_file(self):
        """Файл задачи стенда: запись хвоста стопа пишется туда же, куда её
        пишет возврат проверки, в раздел «Ход работы»."""
        path = os.path.join(self.root, "docs", "tasks", "DK-1.md")
        os.makedirs(os.path.dirname(path), exist_ok=True)
        if not os.path.isfile(path):
            with open(path, "w", encoding="utf-8") as f:
                f.write("# DK-1\n\n## Ход работы\n\n- Постановка: черновик, 2026-10-10.\n")
        return path

    def tails(self):
        """Строки «Хвост:» из файла задачи стенда."""
        path = self.task_file()
        with open(path, encoding="utf-8") as f:
            return [l.rstrip("\n") for l in f.read().splitlines() if l.startswith("- Хвост:")]

    def foreign(self, sid="ffff0001-0000-4000-8000-000000000001", agents=None):
        """Реестр чужой сессии: ручной старт с субагентами, замок он не берёт."""
        d = os.path.join(self.root, "agents")
        os.makedirs(d, exist_ok=True)
        now = time.time()
        body = {"session": sid, "updated": now, "agents": agents or {
            "a1": {"type": "exec-high", "description": "работа DK-1",
                   "output": "", "started": now, "done": 0,
                   "state": "running", "told": False, "job": "subagent"}}}
        with open(os.path.join(d, sid + ".json"), "w", encoding="utf-8") as f:
            json.dump(body, f, ensure_ascii=False)

    def drop(self):
        shutil.rmtree(self.root, ignore_errors=True)


class TestExitClass(unittest.TestCase):
    """Разряд кода выхода для строки журнала. Словарь общий с devkitctl
    stats, и расхождение в нём сломало бы счётчик отказов."""

    def test_zero_is_success(self):
        self.assertEqual(task_run.exit_class(0), "успех")

    def test_one_and_three_are_turnbacks(self):
        self.assertEqual(task_run.exit_class(1), "отворот")
        self.assertEqual(task_run.exit_class(3), "отворот")

    def test_other_codes_are_breakage(self):
        self.assertEqual(task_run.exit_class(2), "поломка")
        self.assertEqual(task_run.exit_class(7), "поломка")


class TestPasses(unittest.TestCase):
    """Голова выходит, а конвейер живёт: следующий проход поднимается тем же
    порядком, пока строка не закрыта."""

    def setUp(self):
        self.stands = []

    def tearDown(self):
        for s in self.stands:
            s.drop()

    def stand(self, **kw):
        s = Stand(**kw)
        self.stands.append(s)
        return s

    def test_second_pass_closes_the_task(self):
        # Первый проход это выход головы с незакрытой задачей: до DK-691 тут
        # конвейер и кончался, окно tmux закрывалось, а задача стояла.
        s = self.stand(plan="работа|закрой")
        r = s.run()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(len(s.orders()), 2)
        self.assertIn("задача закрыта", r.stdout)

    def test_first_order_and_next_order_differ(self):
        s = self.stand(plan="работа|закрой")
        s.run("--order", "Выполни DK-1", "--again", "Продолжай выполнение DK-1")
        self.assertEqual(s.orders(), ["Выполни DK-1", "Продолжай выполнение DK-1"])

    def test_head_exit_is_written_to_journal(self):
        # DoD задачи: выход головы с незакрытой задачей виден в журнале, и
        # строка называет сессию, задачу и её статус на момент выхода.
        s = self.stand(plan="работа|закрой")
        s.run()
        first = [l for l in s.journal() if "выход головы" in l]
        self.assertTrue(first, s.journal())
        self.assertIn("task-DK-1", first[0])
        self.assertIn("DK-1 в in-progress", first[0])
        self.assertIn("\ttask-run\t", first[0])
        self.assertTrue(first[0].endswith("\t0\tуспех"), first[0])

    def test_head_exit_class_naming_in_the_journal(self):
        # Пятый столбец называет разряд тем же словарём, что считает
        # devkitctl stats: штатный отворот головы не смешивается с поломкой.
        s = self.stand(plan="падение")
        s.run()
        lines = [l for l in s.journal() if "выход головы" in l]
        self.assertTrue(lines, s.journal())
        self.assertTrue(lines[0].endswith("\t1\tотворот"), lines[0])

    def test_closed_task_raises_nobody(self):
        s = self.stand(sect="архиве")
        r = s.run()
        self.assertEqual(r.returncode, 0)
        self.assertEqual(s.orders(), [])

    def test_parked_task_stops_the_pipeline(self):
        # Парковка это законный конец: строку ждёт человек, и долбить в неё
        # проходами значит жечь бюджет.
        s = self.stand(plan="паркуй")
        r = s.run()
        self.assertEqual(r.returncode, 0)
        self.assertEqual(len(s.orders()), 1)
        self.assertIn("ждёт человека", r.stdout)

    def test_ask_flag_stops_the_pipeline(self):
        # Предмет DK-839: заказ конвейера перекрывал вопрос человеку. Признак
        # ожидания .ask лежит во входе, парковка ответила отказом (строка не в
        # работе), и конец прохода обязан встать стопом, а не заказывать
        # следующий.
        s = self.stand(plan="вопрос")
        r = s.run()
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(len(s.orders()), 1, s.orders())
        self.assertIn("вопрос", r.stdout)
        self.assertTrue([l for l in s.journal() if "вопрос" in l], s.journal())

    def test_ask_flag_stops_before_the_pass(self):
        # Признак лежит до старта: оболочка не поднимает голову, а встаёт тем
        # же стопом. Так выглядит второй заход после отказа парковки.
        s = self.stand(plan="работа")
        d = os.path.join(s.root, ".devkit", "chat")
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "task-DK-1.ask"), "w", encoding="utf-8") as f:
            f.write("-\n")
        r = s.run()
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [], s.orders())
        self.assertIn("вопрос", r.stdout)

    def test_duty_head_stops_after_one_pass(self):
        # Дежурный кончает разбор одним проходом (DK-1323): исход это вопрос
        # либо черновик, и следующий проход ушёл бы в правки, которых
        # дежурному не положено.
        s = self.stand(plan="работа")
        r = s.run("--order", task_run.DUTY_ORDER + "DK-1: ход упал, исход дежурному")
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(len(s.orders()), 1, s.orders())
        self.assertIn("разбор дежурного", r.stdout)

    def test_lying_reply_beats_the_ask_stop(self):
        # Реплика человека старше ожидания: ждёт он как раз ответа. Голова,
        # поднятая по реплике, проходит ход, а конец прохода снова встаёт
        # стопом: признак ещё лежит.
        s = self.stand(plan="работа")
        d = os.path.join(s.root, ".devkit", "chat")
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "task-DK-1.ask"), "w", encoding="utf-8") as f:
            f.write("-\n")
        s.reply("отвечаю на вопрос")
        r = s.run("--order", REPLY)
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [REPLY], s.orders())
        self.assertIn("лежит реплика", r.stdout)

    def test_user_acceptance_stops_the_pipeline(self):
        s = self.stand(sect="check-user")
        r = s.run()
        self.assertEqual(r.returncode, 0)
        self.assertEqual(s.orders(), [])
        self.assertIn("приёмки человеком", r.stdout)

    def test_mixed_acceptance_with_smoke_stops_the_pipeline(self):
        # Предмет DK-870: вид приёмки show печатает словами «вид mixed» с
        # DK-298, а оболочка искала в его выводе слово «пользовательск». Задачу,
        # ждущую человека, она не узнавала и долбила заказами до воронки. С
        # DK-947 человека такая строка ждёт только с отметкой smoke: агентская
        # половина сценария прогнана, остаток за ним.
        s = self.stand(sect="check-mixed+smoke")
        r = s.run()
        self.assertEqual(r.returncode, 0)
        self.assertEqual(s.orders(), [])
        self.assertIn("приёмки человеком", r.stdout)

    def test_mixed_debt_runs_once_before_human_acceptance(self):
        s = self.stand(sect="check-mixed+smoke")
        order = "Продолжи разбор долга после smoke у XR-1."
        r = s.run("--order", order)
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [order])
        self.assertIn("приёмки человеком", r.stdout)

    def test_lying_reply_beats_the_acceptance_stop(self):
        # Предмет DK-1194: строка в check с приёмкой человека и отметкой smoke
        # ждёт человека, и голова на ней вставала стопом до первого хода. Реплика
        # в чат такой задачи лежала во входе непрочитанной, и ответить в этот чат
        # было нельзя никак, пока задачу не закроют. Лежащая реплика старше
        # ожидания: ждёт человек как раз ответа. Стоп уступает голове с заказом
        # по реплике, его собирает лестница (taskctl run --reply).
        s = self.stand(sect="check-mixed+smoke", plan="закрой")
        s.reply("поясни, чем кончилась проверка")
        r = s.run("--order", REPLY)
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [REPLY], s.orders())
        self.assertIn("лежит реплика", r.stdout)

    def test_lying_reply_beats_the_parked_stop(self):
        # Тот же повод у припаркованной строки: человек ждёт ответа, а не
        # молчания. Статус строки ход не двигает, стоп вернётся сам, едва вход
        # опустеет.
        s = self.stand(sect="blocked", plan="закрой")
        s.reply("что со строкой")
        r = s.run("--order", REPLY)
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [REPLY], s.orders())
        self.assertIn("лежит реплика", r.stdout)

    def test_lying_reply_keeps_the_stop_for_an_ordinary_order(self):
        # Обход стопа привязан к заказу, а не к одному лежащему входу. Голова с
        # обычным «продолжай выполнение», поднятая кнопкой «Запуск» или taskctl
        # run без флага, при лежащей реплике встаёт стопом, как и прежде: её ход
        # двинул бы строку, которую ждёт человек.
        s = self.stand(sect="check-mixed+smoke", plan="закрой")
        s.reply("поясни, чем кончилась проверка")
        r = s.run()
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [])
        self.assertIn("приёмки человеком", r.stdout)

    def test_addressed_reply_keeps_the_acceptance_stop(self):
        # Адрес у реплики это адресат разговора: строка живому окну хода головы
        # не просит, её ждёт та сессия, которой она написана.
        s = self.stand(sect="check-mixed+smoke")
        s.reply("продолжай", sid="aaaa-1111")
        r = s.run()
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual(s.orders(), [])
        self.assertIn("приёмки человеком", r.stdout)

    def test_mixed_without_smoke_is_handed_to_the_checker(self):
        # Кейс 5 DK-947: строка mixed выкачена, а агентскую половину сценария
        # ещё не гоняли. Человек ей не нужен, нужен проверяющий, и стоп «ждёт
        # приёмки человеком» останавливал тут конвейер зря. Оболочка сдаёт
        # строку и уходит: подъём ведут выкат и тик, а замок головы задачи один
        # на ID, и оставшаяся в окне оболочка отбила бы этот подъём.
        s = self.stand(sect="check-mixed", plan="работа")
        r = s.run()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertNotIn("приёмки человеком", r.stdout)
        self.assertIn("сдана проверяющему", r.stdout)
        self.assertEqual(len(s.orders()), 1, s.orders())
        self.assertTrue([l for l in s.journal() if "сдана проверяющему" in l], s.journal())

    def test_agent_author_releases_pipeline_for_independent_check(self):
        s = self.stand(sect="check-agent", plan="работа")
        r = s.run()
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertIn("сдана проверяющему", r.stdout)
        self.assertEqual(len(s.orders()), 1)

    def test_checker_head_hands_the_row_to_nobody(self):
        # Оборотная сторона: голову проверки поднимают заказом прогона на ту же
        # строку mixed без отметки. Сдавать её некому, отметку ставит она сама,
        # и проходы идут обычным порядком.
        s = self.stand(sect="check-mixed", plan="работа")
        r = s.run("--passes", "2", "--order",
                  "Прогони агентскую часть сценария проверки DK-1 на выкаченном коде")
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertNotIn("сдана проверяющему", r.stdout)
        self.assertIn("проходы исчерпаны", r.stdout)
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_agent_acceptance_keeps_the_pipeline(self):
        # Голова, поднятая проверяющим, продолжает независимый сценарий.
        s = self.stand(sect="check-agent", plan="работа|закрой")
        r = s.run("--order", task_run.CHECK_ORDER + "DK-1")
        self.assertEqual(r.returncode, 0)
        self.assertNotIn("приёмки человеком", r.stdout)
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_funnel_stops_after_three_idle_passes(self):
        # Голова выходит быстро и строку не двигает: обычно это сломанное
        # окружение, и шесть попыток тут ничем не лучше трёх.
        s = self.stand(plan="работа")
        r = s.run("--passes", "6")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(len(s.orders()), 3)
        self.assertIn("вхолостую", r.stdout)

    def test_passes_run_out(self):
        s = self.stand(plan="падение")
        r = s.run("--passes", "2")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(len(s.orders()), 2)
        self.assertIn("проходы исчерпаны", r.stdout)

    def test_wait_does_not_spend_the_passes(self):
        # Печатной череде ожидание нужно тем же, чем живой голове: проходов у
        # неё два, а ожиданий три, и потолок их считать не должен.
        s = self.stand(plan="ожидание|ожидание|ожидание|закрой")
        r = s.run("--passes", "2")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(len(s.orders()), 4, s.orders())
        self.assertNotIn("проходы исчерпаны", r.stdout)

    def test_wait_starts_the_idle_count_over(self):
        # Предмет DK-966, печатная череда. Ожидание значит, что работа шла, и
        # счёт холостых после него начинается заново. Без сброса единица от
        # первого прохода доживает через два ожидания до третьей и снимает
        # конвейер, хотя работа между ними шла.
        s = self.stand(plan="работа|ожидание|работа|ожидание|работа|закрой")
        got = s.run("--passes", "8")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "жжёт бюджет" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 6, s.orders())

    def test_surviving_step_is_waited_and_not_idle(self):
        # Предмет DK-722. Долгий шаг печатной головы переживает её выход:
        # голова кладёт метку cmdout и выходит, а оболочка обязана ждать конца
        # шага перед следующим проходом и не считать такой проход воронкой. До
        # правки оболочка поднимала проход поверх идущего слияния, и три
        # быстрых выхода без движения строки гасили конвейер воронкой, а шаг
        # гиб вместе с головой.
        s = self.stand(plan="переживаемый шаг|переживаемый шаг|переживаемый шаг|закрой")
        r = s.run("--passes", "6", extra={"DEVKIT_TEST_STEP_LAP": "1"})
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual([l for l in s.journal() if "вхолостую" in l], [], s.journal())
        waits = [l for l in s.journal() if "переживающий шаг жив" in l]
        self.assertEqual(len(waits), 3, s.journal())
        self.assertEqual(len(s.orders()), 4, s.orders())

    def test_stale_survivor_mark_is_not_waited(self):
        # Метка с чужим живым pid это не шаг: оболочка сверяет имя процесса, а
        # не одно существование pid, и pid теста под именем cmdout не ходит.
        s = self.stand(plan="работа|закрой")
        d = os.path.join(s.root, ".devkit", "cmdout", "20260101T000000-shipctl")
        os.makedirs(d)
        with open(os.path.join(d, "pid"), "w", encoding="utf-8") as f:
            f.write("%d\n" % os.getpid())
        r = s.run("--passes", "3")
        self.assertEqual(r.returncode, 0, s.why(r))
        self.assertEqual([l for l in s.journal() if "переживающий шаг жив" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_head_crash_does_not_stop_the_pipeline(self):
        # Код возврата головы тут не вердикт: вердикт это статус строки, и
        # упавший проход поднимается следующим.
        s = self.stand(plan="падение|закрой")
        r = s.run()
        self.assertEqual(r.returncode, 0)
        self.assertEqual(len(s.orders()), 2)

    def test_board_silence_is_not_a_blind_launch(self):
        s = self.stand()
        env = s.env()
        env["PATH"] = os.environ.get("PATH", "")
        argv = [sys.executable, RUN, "DK-1", "-C", s.root, "--",
                os.path.join(s.bin, "claude-stub")]
        r = subprocess.run(argv, capture_output=True, text=True, env=env)
        self.assertEqual(r.returncode, 2)
        self.assertEqual(s.orders(), [])


class TestReplyHeadSleepsQuietly(unittest.TestCase):
    """Голова, поднятая репликой, засыпает тем же ожиданием, каким её пропустил
    предполёт, и человека к этому стопу не зовёт: он только что писал в этот
    чат сам. Признак replied читают все три стопа ожидания, и живая голова после
    прохода в том числе: прежде она стопила громко, и баннер приходил человеку
    сразу после его же реплики."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-reply-")
        self.addCleanup(shutil.rmtree, self.root, True)
        d = os.path.join(self.root, ".devkit", "chat")
        os.makedirs(d)
        with open(os.path.join(d, "task-DK-1.in"), "w", encoding="utf-8") as f:
            f.write("2026-09-26 21:41, из дашборда: поясни, чем кончилась проверка\n")

    def pipeline(self, order):
        pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--order", order, "--", "claude"]))
        # Доска стенда: строка в Check с приёмкой человека и стоящей отметкой
        # smoke, ровно та, что ждёт человека. Клиента, реестра и окна тут нет,
        # проход разыгрывается ответами вместо них.
        pipe.show = lambda: "check\n"
        pipe.status = lambda said: "check"
        pipe.waits_user = lambda said, sect: True
        pipe.raise_head = lambda order, first=False: None
        pipe.wait_session = lambda: "sid"
        pipe.wait_turn = lambda n: "конец"
        pipe.drop_head = lambda: None
        pipe.shout = unittest.mock.Mock()
        return pipe

    def test_live_reply_head_stops_quietly(self):
        pipe = self.pipeline(REPLY)
        with self.assertRaises(SystemExit) as got:
            pipe.run_live()
        self.assertEqual(got.exception.code, 0)
        self.assertTrue(pipe.replied, "предполёт не пропустил голову по реплике")
        self.assertEqual(pipe.shout.call_count, 0, pipe.shout.call_args_list)

    def test_ordinary_head_stops_loudly_before_the_pass(self):
        pipe = self.pipeline("Продолжай выполнение DK-1")
        with self.assertRaises(SystemExit):
            pipe.run_live()
        self.assertFalse(pipe.replied)
        # Лежащая во входе реплика для обычной головы это хвост: её никто не
        # поднимал, и стоп уносит её с собой. Уведомления два: хвост и стоп.
        self.assertEqual(pipe.shout.call_count, 2, pipe.shout.call_args_list)
        self.assertEqual(pipe.shout.call_args_list[0][0][0], "run_tail")
        self.assertEqual(pipe.shout.call_args_list[1][0][0], "task_check")


class TestLiveHead(unittest.TestCase):
    """Голова не выходит: проходы приходят репликами в одну живую сессию, а
    конец прохода оболочка узнаёт отметкой хука."""

    def setUp(self):
        self.stands = []

    def tearDown(self):
        for s in self.stands:
            s.drop()

    def stand(self, **kw):
        s = Stand(live=True, **kw)
        self.stands.append(s)
        return s

    def test_one_process_serves_every_pass(self):
        # Прежде каждый проход поднимал своего клиента, и всё, чего голова не
        # дождалась, гибло вместе с процессом (DK-720, шесть проходов подряд).
        s = self.stand(plan="работа|закрой")
        got = s.run("--order", "Выполни DK-1", "--again", "Продолжай DK-1")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(s.orders(), ["Выполни DK-1", "Продолжай DK-1"], s.orders())
        self.assertEqual(len(set(s.lines("pids"))), 1, s.lines("pids"))

    def test_long_step_lives_through_the_pass(self):
        # Живучесть долгого шага: работа, отданная первым проходом наружу,
        # доживает до конца, потому что процесс головы не выходит между
        # проходами и не уносит её с собой.
        s = self.stand(plan="фон|ждать фон|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(len(set(s.lines("pids"))), 1, s.lines("pids"))
        self.assertEqual(s.lines("фон"), ["готово"], "долгий шаг не доработал")

    def test_live_head_drops_the_headless_mark(self):
        # Метку печатного режима ставит дашборд, а рубеж синхронности по ней
        # отбивает фоновый ход (DK-678). Живому окну она не по адресу: фоновый
        # ребёнок тут переживает конец хода.
        s = self.stand(plan="закрой")
        s.run()
        self.assertEqual(s.lines("headless"), [], s.lines("headless"))

    def test_headless_pass_keeps_the_mark(self):
        # Печатной голове метку ставит сама оболочка и своим именем (DK-722):
        # конвейер, поднятый с --headless из живого терминала, наследует
        # entrypoint того окна (замер DK-691), и без метки рубеж синхронности
        # считал бы проход живым окном, а долгий шаг конвейера гиб вместе с
        # головой.
        s = self.stand(plan="закрой")
        s.run("--headless")
        self.assertEqual(s.lines("headless"), ["task-run"], s.lines("headless"))

    # Наследство чужой агентской сессии, каким его видит окно конвейера:
    # tmux-сервер раздаёт окружение той сессии, из которой его завели, а клиент
    # ставит свои пары каждому вызову Bash (DK-852). Каталог конфигурации чужой
    # подписки сюда же: голый клиент головы не должен его видеть (DK-1364).
    FOREIGN = {"CLAUDE_CODE_SESSION_ID": "чужая-сессия",
               "CLAUDE_CODE_CHILD_SESSION": "1",
               "CLAUDECODE": "1",
               "CLAUDE_CODE_ENTRYPOINT": "claude-vscode",
               "CLAUDE_PID": "4242",
               "AI_AGENT": "1",
               "CLAUDE_CONFIG_DIR": "/чужой/каталог/подписки"}

    def test_live_head_drops_the_foreign_session(self):
        # Предмет DK-852: голова получала метку субагента и чужой ID сессии, и
        # первый же agentctl plan отвечал ей отказом. Дашборд эту чистку делает
        # сам перед подъёмом окна, а подъём из тика и руками её не проходил.
        s = self.stand(plan="закрой")
        s.run(extra=dict(self.FOREIGN))
        got = dict(l.split("=", 1) for l in s.lines("окружение"))
        for name in self.FOREIGN:
            self.assertEqual(got[name], "", "%s доехала до живой головы" % name)

    def test_live_head_keeps_hidden_and_drops_config_dir(self):
        # Чистка снимает чужое, а признак hidden оставляет: его подъёмщик ставит
        # нарочно, и читает его хук старта уже в самой голове. Каталог
        # конфигурации подписки снимается наравне с чужим наследством: свой
        # кладёт agentctl exec поверх очищенного окружения, а голый клиент без
        # обвязки не должен видеть чужой CLAUDE_CONFIG_DIR из tmux (DK-1364).
        s = self.stand(plan="закрой")
        extra = dict(self.FOREIGN)
        extra.update({"DEVKIT_HIDDEN": "1"})
        s.run(extra=extra)
        got = dict(l.split("=", 1) for l in s.lines("окружение"))
        self.assertEqual(got["CLAUDE_CONFIG_DIR"], "", "чужой CLAUDE_CONFIG_DIR доехал до живой головы")
        self.assertEqual(got["DEVKIT_HIDDEN"], "1")

    def test_headless_pass_drops_the_foreign_session(self):
        # Печатной голове чужое наследство мешает тем же: план она ведёт той же
        # командой, а ID сессии у неё свой.
        s = self.stand(plan="закрой")
        s.run("--headless", extra=dict(self.FOREIGN))
        got = dict(l.split("=", 1) for l in s.lines("окружение"))
        for name in self.FOREIGN:
            self.assertEqual(got[name], "", "%s доехала до печатной головы" % name)

    def test_registry_holds_one_record_for_the_task(self):
        # Предмет DK-723: череда проходов давала по записи на проход, и список
        # чатов дашборда рисовал задачу столькими строками, сколько было
        # проходов.
        s = self.stand(plan="работа|работа|закрой")
        s.run()
        rows = [l for l in s.lines(os.path.join(".devkit", "sessions.log"))
                if " tmux task-DK-1 " in l]
        self.assertEqual(len(rows), 1, rows)

    def test_headless_flag_returns_the_passes(self):
        # Запасной вход остаётся рабочим: по флагу конвейер идёт проходами, и
        # каждый проход это свой процесс со своим заказом через -p.
        s = self.stand(plan="работа|закрой")
        got = s.run("--headless", "--order", "Выполни DK-1", "--again", "Продолжай DK-1")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(s.orders(), ["Выполни DK-1", "Продолжай DK-1"], s.orders())

    def test_headless_parking_stops_as_before(self):
        # Печатной череде парковка кончает конвейер как и прежде: своей
        # сессии у неё нет, страж живости пуст, и стоп зовёт человека (DK-898).
        s = Stand(plan="паркуй")
        self.stands.append(s)
        got = s.run("--headless")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertTrue([l for l in s.journal() if "запаркована и ждёт человека" in l],
                        s.journal())

    def test_no_live_window_returns_the_passes(self):
        # Машина без tmux и окно, которого нет: живую голову вести негде.
        s = Stand(plan="работа|закрой")
        self.stands.append(s)
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_standing_question_calls_the_human(self):
        # Права машинного контура покрывают не всё, и сессия, вставшая на
        # незнакомом запросе разрешения, снаружи неотличима от долгой работы.
        s = self.stand(plan="вопрос|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertTrue(said, s.journal())
        self.assertIn("permission_prompt", said[0])

    def test_question_without_a_turn_mark_calls_the_human(self):
        # Отметки хода нет вовсе: хук turn-mark.py не лёг в настройки харнеса к
        # подъёму сессии. Вопрос разрешения при этом записал уведомитель, и
        # оболочка обязана позвать человека по его строке, а не молчать до
        # получаса тишины.
        s = self.stand(plan="немой вопрос|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertTrue(said, s.journal())
        self.assertIn("permission_prompt", said[0])

    def test_one_question_calls_the_human_once(self):
        # Каналов у вопроса два, и один запрос разрешения приходит обоими. Зов
        # об одном и том же вопросе человеку нужен один. Отметки хода и строка
        # уведомителя тут в одной пачке, а первым в ней лежит «начат», которым
        # проход открылся: сброс придержания на нём звал человека дважды про
        # один вопрос (DK-966).
        s = self.stand(plan="вопрос дважды|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertEqual(len(said), 1, s.journal())

    def test_second_question_of_the_same_kind_calls_again(self):
        # Второй вопрос той же причины это другой вопрос. Придержание повтора
        # держится за время события, и молчать о втором нельзя: его строку
        # оболочка уже вычитала, и второй раз она ей не попадётся.
        s = self.stand(plan="два вопроса|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertEqual(len(said), 2, s.journal())

    def test_question_after_the_turn_resumed_calls_again(self):
        # Ход пошёл дальше, значит прошлый вопрос закрыт. Вопрос той же причины
        # в следующем проходе зовёт человека заново, даже пришедший секундой
        # позже первого.
        s = self.stand(plan="вопрос|вопрос|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertEqual(len(said), 2, s.journal())

    def test_mute_session_is_named_aloud(self):
        # Ни одной отметки за срок: хук отметки хода не подключён либо окно
        # замёрзло. Молчание тут неотличимо от работы, и назвать его надо вслух.
        # Срок вдвое длиннее тишины шага: зов обязан успеть раньше отметки
        # конца, иначе проход кончился бы снятием окна.
        s = self.stand(plan="молчит|закрой", mute="2")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertTrue([l for l in s.journal() if "молчит" in l], s.journal())

    def test_mute_window_is_taken_down(self):
        # Предмет DK-1454: молчание не держит окно вечно. Первый зов даёт ещё
        # одно такое же окно на отметку, а вторая тишина подряд снимает окно и
        # освобождает замок. Живой процесс без признаков работы это не работа.
        s = self.stand(plan="молчит", mute="1")
        got = s.run()
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "молчит" in l], s.journal())
        down = [l for l in s.journal() if "окно снято, замок освобождён" in l]
        self.assertTrue(down, s.journal())
        self.assertIn("строку поднимет тик", down[0])
        self.assertFalse(os.path.exists(os.path.join(s.root, ".devkit",
                                                    "task-DK-1.lock")),
                         "замок остался у снятого окна")

    def test_startup_window_is_taken_down(self):
        # Ход, не начавшийся за свой срок, тоже не работа: хук отметки хода не
        # лежит в настройках сессии, и два окна без «начат» кончаются тем же
        # снятием окна.
        s = self.stand(plan="молчит", mute="5")
        got = s.run(extra={"DEVKIT_TEST_NO_START": "1",
                          "DEVKIT_TASK_STARTUP": "1"})
        self.assertEqual(got.returncode, 1, s.why(got))
        said = [l for l in s.journal() if "не начался" in l]
        self.assertTrue(said, s.journal())
        self.assertTrue([l for l in s.journal() if "окно снято, замок освобождён" in l],
                        s.journal())

    def test_confirmed_wait_is_not_named_mute(self):
        # Стоящий вопрос дольше срока тишины: ожидание человека подтверждено и
        # зависанием не объявляется (DK-1454). Ни зова «молчит», ни снятия окна,
        # а замок в ожидании жив.
        s = self.stand(plan="долгий вопрос|закрой", mute="1")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "молчит" in l], [], s.journal())
        said = [l for l in s.journal() if "ждёт человека" in l]
        self.assertTrue(said, s.journal())

    def test_human_reply_holds_the_order(self):
        # Реплику человека панель подаёт в это же окно, и свой заказ поверх неё
        # встал бы второй строкой ввода.
        s = self.stand(plan="чужой|закрой", pause="1")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertTrue([l for l in s.journal() if "ход уже начат репликой человека" in l],
                        s.journal())
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_live_agents_hold_the_order(self):
        # Предмет DK-870: голова раздала работу фоновым субагентам и ждёт их
        # конца. Заказ на такой проход не подаётся, ход поднимает конец
        # субагента, а не оболочка.
        s = self.stand(plan="субагенты|закрой", pause="1")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        told = [l for l in s.journal() if "живых субагентах" in l]
        self.assertTrue(told, s.journal())
        self.assertIn("exec-high", told[0])
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_live_agents_do_not_feed_the_funnel(self):
        # Три коротких прохода подряд при живых субагентах. До DK-870 воронка
        # снимала на третьем окно вместе с субагентами, и работа исполнителя
        # пропадала (так погиб exec-high на седьмой минуте DK-864).
        s = self.stand(plan="субагенты|субагенты|субагенты|закрой")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "вхолостую" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 4, s.orders())

    def test_live_command_holds_the_order(self):
        # Предмет DK-979: голова запустила фоновую команду оболочки и ушла
        # ждать её конца. Заказ на такой проход не подаётся, ход поднимает
        # конец команды, а не оболочка.
        s = self.stand(plan="фоновая команда|закрой", pause="1")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        told = [l for l in s.journal() if "живой фоновой команде" in l]
        self.assertTrue(told, s.journal())
        self.assertIn("shipctl merge DK-1", told[0])
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_live_command_does_not_feed_the_funnel(self):
        # Три коротких прохода подряд при живой фоновой команде. Так встала
        # голова DK-941: воронка сняла окно на четвёртой секунде ожидания.
        s = self.stand(plan="фоновая команда|фоновая команда|фоновая команда|закрой")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "вхолостую" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 4, s.orders())

    def test_parking_with_live_subagent_keeps_the_window(self):
        # Предмет DK-898. Голова запарковала DK-1 и тем же ходом ушла в другую
        # задачу окна, оставив живого субагента; так встал конвейер
        # task-DK-880, и субагент DK-888 прожил 12 секунд. Страж живости стоит
        # раньше стопа: конвейер по запаркованной кончается, окно живёт до
        # конца головы, и ход по концу субагента доходит до сторожа.
        s = self.stand(plan="паркуй с субагентом")
        got = s.run(extra={"DEVKIT_TEST_IDLE_QUIT": "2"})
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "при живой работе" in l], s.journal())
        keeper = [l for l in s.journal() if "конец хода при стороже окна" in l]
        self.assertEqual(len(keeper), 2, s.journal())
        self.assertIn("(кончен)", keeper[0])
        self.assertIn("(голова вышла)", keeper[1])
        self.assertEqual([l for l in s.journal() if "запаркована и ждёт человека" in l],
                         [], s.journal())
        self.assertEqual(s.orders(), ["Продолжай выполнение DK-1"], s.orders())
        self.assertEqual(len(set(s.lines("pids"))), 1, s.lines("pids"))

    def test_parking_with_live_command_keeps_the_window(self):
        # Та же передача окна с фоновой командой оболочки (DK-941): страж
        # держит окно и за неё, и голова доживает до конца команды.
        s = self.stand(plan="паркуй с командой")
        got = s.run(extra={"DEVKIT_TEST_IDLE_QUIT": "2"})
        self.assertEqual(got.returncode, 1, s.why(got))
        told = [l for l in s.journal() if "при живой работе" in l]
        self.assertTrue([l for l in told if "shipctl merge DK-1" in l], s.journal())
        keeper = [l for l in s.journal() if "конец хода при стороже окна" in l]
        self.assertEqual(len(keeper), 2, s.journal())
        self.assertIn("(кончен)", keeper[0])
        self.assertEqual([l for l in s.journal() if "запаркована и ждёт человека" in l],
                         [], s.journal())
        self.assertEqual(s.orders(), ["Продолжай выполнение DK-1"], s.orders())

    def test_parking_silence_closes_the_window_honestly(self):
        # Замечание ревью DK-898: обычный конец переданного окна это тишина
        # головы без живой работы, а не замерзание. Сторож закрывает окно сам
        # с честной формулировкой по тому же ритму в два окна тишины, и зов
        # запуска с unhang на этой дороге не звучат вовсе.
        s = self.stand(plan="паркуй с субагентом")
        got = s.run(extra={"DEVKIT_TEST_IDLE_QUIT": "30",
                           "DEVKIT_TASK_MUTE": "2"})
        self.assertEqual(got.returncode, 1, s.why(got))
        keeper = [l for l in s.journal() if "конец хода при стороже окна" in l]
        self.assertEqual(len(keeper), 2, s.journal())
        self.assertIn("(тишина переданного окна)", keeper[1])
        told = [l for l in s.journal() if "молчит без живой работы" in l]
        self.assertTrue([l for l in told if "ещё одно окно тишины" in l], s.journal())
        self.assertTrue([l for l in s.journal() if "окно снято" in l], s.journal())
        self.assertEqual([l for l in s.journal() if "запрос доверия" in l],
                         [], s.journal())
        self.assertEqual([l for l in s.journal() if "не начался" in l], [], s.journal())
        self.assertEqual([l for l in s.journal() if "ни одной отметки хода" in l],
                         [], s.journal())
        self.assertEqual([l for l in s.journal() if "запаркована и ждёт человека" in l],
                         [], s.journal())

    def test_parking_without_live_work_stops_as_before(self):
        # Парковка без живой работы кончает конвейер по-старому: строка ждёт
        # человека, окно снимается, ответ поднимет её тиком.
        s = self.stand(plan="паркуй")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertTrue([l for l in s.journal() if "запаркована и ждёт человека" in l],
                        s.journal())

    def test_live_agents_outlast_the_silence_windows(self):
        # Предмет DK-1463, ночь 26.10: проход кончился при живом субагенте, и
        # голова молчит дольше двух окон тишины, пока работа идёт. Молчание
        # такой головы законно, ход поднимет конец работы, и ни «не начался»,
        # ни снятия окна тишина не объявляет.
        s = self.stand(plan="субагенты|закрой", pause="1")
        got = s.run(extra={"DEVKIT_TASK_STARTUP": "1",
                           "DEVKIT_TEST_WORK_LAP": "4"})
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "не начался" in l], [], s.journal())
        self.assertEqual([l for l in s.journal() if "окно снято" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_live_command_outlasts_the_silence_windows(self):
        # Та же ночь вторым корнем: вложенный agentctl run ушёл в фон, голова
        # кончила ход и молчит дольше двух окон тишины. Живая команда держит
        # окно, а конец её поднимает ход.
        s = self.stand(plan="фоновая команда|закрой", pause="1")
        got = s.run(extra={"DEVKIT_TASK_STARTUP": "1",
                           "DEVKIT_TEST_WORK_LAP": "4"})
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "не начался" in l], [], s.journal())
        self.assertEqual([l for l in s.journal() if "окно снято" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_silence_after_the_work_end_keeps_both_windows(self):
        # Довооружение DK-1454, продолженное DK-1693: работа кончилась, а
        # голову конец её не разбудил. Оболочка подаёт заказ сама, ровно один,
        # и не разбудившаяся после него голова получает оба окна тишины, как и
        # не поднявшаяся вовсе: зов стоит после конца работы, окна прошли,
        # окно снято.
        s = self.stand(plan="субагенты", pause="1")
        got = s.run(extra={"DEVKIT_TASK_STARTUP": "1",
                           "DEVKIT_TASK_WAKE_GRACE": "0",
                           "DEVKIT_TEST_WORK_LAP": "3",
                           "DEVKIT_TEST_WORK_WAKE": "0",
                           "DEVKIT_TEST_ORDER_SILENT": "1"})
        self.assertEqual(got.returncode, 1, s.why(got))
        said = [l for l in s.journal() if "не начался" in l]
        self.assertTrue(said, s.journal())
        self.assertTrue([l for l in s.journal() if "окно снято, замок освобождён" in l],
                        s.journal())
        self.assertTrue([l for l in s.journal() if "заказ прохода 2 подан оболочкой" in l],
                        s.journal())
        # Заказ после конца работы подан ровно один: второй строки ввода у
        # молчащей головы нет.
        self.assertEqual(len([l for l in s.lines("inbox")]), 1, s.lines("inbox"))
        # Зов тишины стоит после конца работы, а не в её середине: окна
        # считаются от конца работы.
        work = [l for l in s.journal() if "живых субагентах" in l][0]
        wake = datetime.strptime(said[0].split("\t", 1)[0], task_run.STAMP)
        gone = datetime.strptime(work.split("\t", 1)[0], task_run.STAMP)
        self.assertGreaterEqual((wake - gone).total_seconds(), 3.0,
                                "зов тишины пришёл раньше конца работы")

    def test_work_end_without_a_wake_gets_one_order(self):
        # Предмет DK-1693, инцидент INC-20261111-14: фоновая команда кончилась,
        # а голову конец её не разбудил. Оболочка подаёт следующий заказ сама,
        # ровно один, и задача продолжает разрешённые этапы без вмешательства
        # человека и без инцидента о неначатом ходе.
        s = self.stand(plan="фоновая команда|закрой", pause="1")
        got = s.run(extra={"DEVKIT_TASK_WAKE_GRACE": "0",
                           "DEVKIT_TEST_WORK_WAKE": "0"})
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(len(s.orders()), 2, s.orders())
        self.assertTrue([l for l in s.journal() if "заказ прохода 2 подан оболочкой" in l],
                        s.journal())
        self.assertEqual([l for l in s.journal() if "не начался" in l], [], s.journal())
        self.assertEqual(s.lines("простой"), [], s.lines("простой"))
        # Ревью DK-1694: заказ назван проходом 2, и конец того же прохода
        # журнал зовёт номером 2, а не повторяет номер кончившегося первого.
        ends = [l for l in s.journal() if "конец прохода живой головы" in l]
        self.assertTrue(ends, s.journal())
        self.assertIn("проход 2 из", ends[-1], s.journal())
        self.assertEqual(len([l for l in ends if "проход 1 из" in l]), 1, s.journal())

    def test_work_end_stray_reply_still_gets_one_order(self):
        # Тот же конец команды, но голова ответила уведомлению репликой без
        # отметки «начат»: конец хода непарный, лишняя отметка не создаёт
        # пустого прохода, заказ всё равно один, и инцидента нет.
        s = self.stand(plan="фоновая команда|закрой", pause="1")
        got = s.run(extra={"DEVKIT_TASK_WAKE_GRACE": "0",
                           "DEVKIT_TEST_WORK_WAKE": "0",
                           "DEVKIT_TEST_WORK_STRAY": "1"})
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(len(s.orders()), 2, s.orders())
        self.assertTrue([l for l in s.journal() if "непарная отметка" in l], s.journal())
        self.assertEqual([l for l in s.journal() if "не начался" in l], [], s.journal())
        self.assertEqual(s.lines("простой"), [], s.lines("простой"))

    def test_silence_before_late_work_keeps_both_windows(self):
        # Довооружение DK-1463 по ревью, продолженное DK-1693: работа вернулась
        # из другого окна сессии позже своего конца, простояла дольше срока
        # тишины и кончилась без зова головы. Оболочка стоит при живой работе
        # без зова вовсе, заказ подаёт после конца всей работы, и молчащая
        # после него голова снимается окнами тишины: зов звучит один и стоит
        # после конца поздней работы.
        s = self.stand(plan="субагенты", pause="1")
        got = s.run(extra={"DEVKIT_TASK_STARTUP": "2",
                           "DEVKIT_TASK_WAKE_GRACE": "1",
                           "DEVKIT_TEST_WORK_LAP": "1",
                           "DEVKIT_TEST_WORK_WAKE": "0",
                           "DEVKIT_TEST_WORK_SECOND_GAP": "3",
                           "DEVKIT_TEST_WORK_SECOND_LAP": "4",
                           "DEVKIT_TEST_ORDER_SILENT": "1"})
        self.assertEqual(got.returncode, 1, s.why(got))
        said = [l for l in s.journal() if "не начался: проверь" in l]
        self.assertEqual(len(said), 1, s.journal())
        self.assertTrue([l for l in s.journal() if "окно снято, замок освобождён" in l],
                        s.journal())
        self.assertTrue([l for l in s.journal() if "заказ прохода 2 подан оболочкой" in l],
                        s.journal())
        # Зов стоит после конца поздней работы: до того оболочка молчит.
        work = [l for l in s.journal() if "живых субагентах" in l][0]
        wake = datetime.strptime(said[0].split("\t", 1)[0], task_run.STAMP)
        gone = datetime.strptime(work.split("\t", 1)[0], task_run.STAMP)
        self.assertGreaterEqual((wake - gone).total_seconds(), 8.0,
                                "зов тишины пришёл раньше конца поздней работы")

    def test_waiting_head_lives_three_passes(self):
        # Предмет DK-899. Ход кончился отчётом об ожидании машинного события,
        # и до этой задачи оболочка считала такой проход холостым наравне с
        # головой, вылетевшей на подъёме: на третьем она снимала окно вместе с
        # работой (DK-893 и DK-510 за одну ночь). Отметку ожидания ставит
        # сессия, и три таких прохода подряд конвейер переживает.
        s = self.stand(plan="ожидание|ожидание|ожидание|закрой")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "вхолостую" in l], [], s.journal())
        held = [l for l in s.journal() if "кончился ожиданием" in l]
        self.assertEqual(len(held), 3, s.journal())
        self.assertIn("срок", held[0])
        self.assertIn("жду соседа", held[0])
        self.assertEqual(len(s.orders()), 4, s.orders())

    def test_extra_turn_end_does_not_close_a_pass(self):
        # Предмет DK-966. Стоп-хук сторожа жалуется на непрочитанный отчёт,
        # голова отвечает второй репликой, и на один «начат» приходит две
        # отметки конца. Лишняя доставалась следующему проходу и закрывала его
        # за ноль секунд: так конвейер DK-962 снял голову при живом
        # исполнителе. Проходов тут ровно столько, сколько ходов, а лишняя
        # отметка названа в журнале.
        s = self.stand(plan="лишний конец|молчит|закрой")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 0, s.why(got))
        ends = [l for l in s.journal() if "конец прохода живой головы" in l]
        self.assertEqual(len(ends), 3, s.journal())
        self.assertTrue([l for l in s.journal() if "непарная отметка" in l], s.journal())
        self.assertEqual(s.lines("поверх"), [], s.why(got))

    def test_wait_starts_the_idle_count_over(self):
        # Предмет DK-966. Честное машинное ожидание значит, что работа шла, а
        # воронка ловит подряд идущие пустые проходы. До правки единица от
        # утреннего прохода доживала через три ожидания до вечера и снимала
        # окно третьей.
        s = self.stand(plan="работа|ожидание|работа|ожидание|работа|закрой")
        got = s.run("--passes", "8")
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([l for l in s.journal() if "жжёт бюджет" in l], [], s.journal())
        self.assertEqual(len(s.orders()), 6, s.orders())

    def test_head_without_a_wait_mark_meets_the_funnel(self):
        # Обратная сторона: тот же короткий проход без отметки это по-прежнему
        # воронка, и на третьем оболочка встаёт. Ожидание не должно оказаться
        # дырой, через которую сломанная голова крутит цикл до конца квоты.
        s = self.stand(plan="работа")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "вхолостую" in l], s.journal())
        self.assertEqual(len(s.orders()), 3, s.orders())

    def test_wait_ends_on_the_event_before_the_deadline(self):
        # Срок у отметки минута, а событие приходит через полсекунды: оболочка
        # обязана вернуться к работе по событию, а не отстоять весь срок.
        s = self.stand(plan="ожидание события|закрой")
        got = s.run("--passes", "6")
        self.assertEqual(got.returncode, 0, s.why(got))
        done = [l for l in s.journal() if "ожидание прохода" in l]
        self.assertTrue(done, s.journal())
        self.assertIn("(событие)", done[0])
        self.assertEqual(len(s.orders()), 2, s.orders())

    def test_trimmed_journal_does_not_repeat_a_turn(self):
        # Журнал отметок общий на машину и режется по размеру. Оболочка, что
        # читала его по смещению, после реза перечитывала файл с начала и
        # принимала свою прошлую отметку за конец текущего прохода. Заказ тогда
        # уходил поверх идущего хода.
        s = self.stand(plan="работа|ротация|закрой")
        got = s.run()
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual(s.lines("поверх"), [], "заказ ушёл поверх идущего хода")
        self.assertEqual(len(s.orders()), 3, s.orders())
        # Проходов было три, и строк о конце прохода в журнале ровно три.
        # Лишняя это призрак: оболочка сочла проход кончившимся по своей же
        # старой отметке, вернувшейся после реза.
        ends = [l for l in s.journal() if "конец прохода живой головы" in l]
        self.assertEqual(len(ends), 3, ends)

    def test_lost_journal_names_the_human_and_takes_the_window_down(self):
        # Журнала отметок нет вовсе: снят руками, стёрт уборкой дома. Конца
        # прохода по нему не узнать никогда: зов человека назван вслух, а после
        # второго окна тишины окно снимается, строку поднимет тик (DK-1454).
        s = self.stand(plan="работа|потеря", mute="1")
        got = s.run()
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "молчит" in l], s.journal())
        down = [l for l in s.journal() if "окно снято, замок освобождён" in l]
        self.assertTrue(down, s.journal())
        self.assertIn("строку поднимет тик", down[0])

    def test_dead_head_stops_the_pipeline(self):
        # Клиент вышел раньше задачи: окно закрывается, и с экрана дашборда это
        # неотличимо от штатного конца.
        s = self.stand(plan="падение")
        got = s.run()
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "живая голова вышла" in l], s.journal())


class TestLiveRotation(unittest.TestCase):
    """Ротация живой головы по порогу контекста (DK-662): сжатие остаётся
    первым дешёвым шагом, эта мерка идёт вторым порогом поверх него. Хвост
    пишется файлом до строки журнала, при живых субагентах ротация не идёт, а
    печатная голова не ротируется вовсе: её проходы и так одноразовые."""

    def setUp(self):
        self.stands = []

    def tearDown(self):
        for s in self.stands:
            s.drop()

    def stand(self, **kw):
        s = Stand(live=True, **kw)
        self.stands.append(s)
        return s

    def over(self, s, **kw):
        """Окружение с контекстом над порогом и головой, которая дописывает
        хвост по заказу. Ключ без DEVKIT_TEST_TAIL разводит ротацию
        состоявшуюся и отложенную: без пути стаб играет заказ как обычный
        проход, и хвоста нет."""
        env = {"DEVKIT_CONTEXT_TOKENS": "900000", "DEVKIT_TEST_ROTATE_LIMIT": "150000",
               "DEVKIT_TEST_TAIL": s.tail}
        env.update(kw)
        return env

    def rotated(self, s):
        """Строка журнала о ротации: оба адреса на месте."""
        return [l for l in s.journal() if "ротация" in l and "пересоздана" in l]

    def test_over_threshold_rotates_the_head(self):
        # Контекст прошёл порог: проход получает заказ хвоста, голова дописывает
        # сводку файлом, сессия снимается и поднимается новая с вводной хвоста,
        # а строка журнала называет оба адреса и пишется после нового.
        s = self.stand(plan="работа|работа|закрой")
        got = s.run(extra=self.over(s))
        self.assertEqual(got.returncode, 0, s.why(got))
        # Проходов три: обычный, заказ хвоста и вводная хвоста. Вводная
        # многострочная, и по строкам файла заказов их две, поэтому счёт
        # проходов идёт по pid стаба: одному на проход.
        pids = s.lines("pids")
        self.assertEqual(len(pids), 3, pids)
        orders = s.orders()
        tail_orders = [o for o in orders if o.startswith(task_run.ROTATE_ORDER)]
        self.assertEqual(len(tail_orders), 1, orders)
        self.assertIn(s.tail, tail_orders[0], orders)
        with open(s.calls, encoding="utf-8") as f:
            body = f.read()
        self.assertTrue(body.endswith("%s\n\nХвост прежней сессии в %s: начни с него.\n"
                                      % (orders[0], s.tail)), body)
        self.assertTrue(os.path.isfile(s.tail), "хвост ротации не дописан")
        marks = [c for c in s.rotate_calls() if "--mark" in c]
        self.assertEqual(len(marks), 1, s.rotate_calls())
        self.assertIn("--old %s" % SID, marks[0], marks)
        self.assertIn("--new %s" % SID2, marks[0], marks)
        self.assertTrue(self.rotated(s), s.journal())
        # Сессий у окна было две: голову действительно пересоздали.
        self.assertEqual(len(set(s.lines("pids"))), 2, s.lines("pids"))

    def test_under_threshold_keeps_the_session(self):
        # Под порогом всё идёт как шло: одна сессия, заказа хвоста нет.
        s = self.stand(plan="работа|закрой")
        got = s.run(extra={"DEVKIT_CONTEXT_TOKENS": "10", "DEVKIT_TEST_TAIL": s.tail})
        self.assertEqual(got.returncode, 0, s.why(got))
        self.assertEqual([o for o in s.orders() if o.startswith(task_run.ROTATE_ORDER)],
                         [], s.orders())
        self.assertEqual([c for c in s.rotate_calls() if "--mark" in c], [],
                         s.rotate_calls())
        self.assertEqual(len(set(s.lines("pids"))), 1, s.lines("pids"))

    def test_rotation_waits_for_live_agents(self):
        # При живых субагентах ротация не идёт: их конец поднимает ход, и до
        # мерки контекста граница прохода добирается только по чистому реестру.
        s = self.stand(plan="субагенты|работа|закрой")
        got = s.run(extra=self.over(s))
        self.assertEqual(got.returncode, 0, s.why(got))
        marks = [c for c in s.rotate_calls() if "--mark" in c]
        self.assertEqual(len(marks), 1, s.rotate_calls())
        self.assertTrue(self.rotated(s), s.journal())

    def test_rotation_gives_up_without_the_tail(self):
        # Голова приняла заказ хвоста за обычное продолжение и сводку не
        # дописала: ротация откладывается со строкой в журнале, строка журнала
        # ротации не пишется, а проходы идут и кончаются своим потолком.
        s = self.stand(plan="работа|работа|работа")
        got = s.run("--passes", "4",
                    extra={"DEVKIT_CONTEXT_TOKENS": "900000",
                           "DEVKIT_TEST_ROTATE_LIMIT": "150000"})
        self.assertEqual(got.returncode, 1, s.why(got))
        self.assertTrue([l for l in s.journal() if "хвост ротации не дописан" in l],
                        s.journal())
        self.assertEqual([c for c in s.rotate_calls() if "--mark" in c], [],
                         s.rotate_calls())
        self.assertFalse(os.path.isfile(s.tail), "хвоста никто не дописывал")

    def test_printed_head_is_never_rotated(self):
        # Печатная голова это череда одноразовых прогонов: мерки контекста и
        # строки журнала ротации у неё нет, проходы идут как шли. Счётчик
        # подставлен и над порогом: отсутствие ротации это не молчание счётчика.
        # Проба имени профиля (DK-1364) зовёт agentctl harness --json на старте
        # каждого прогона и ротацией не считается: за счётом остаётся всё
        # остальное, лишний зов утилиты тест увидит.
        s = Stand(plan="работа|закрой")
        self.stands.append(s)
        got = s.run(extra={"DEVKIT_CONTEXT_TOKENS": "900000",
                           "DEVKIT_TEST_ROTATE_LIMIT": "150000"})
        self.assertEqual(got.returncode, 0, s.why(got))
        rest = [c for c in s.rotate_calls() if not c.startswith("harness")]
        self.assertEqual(rest, [], s.rotate_calls())
        self.assertEqual([o for o in s.orders() if o.startswith(task_run.ROTATE_ORDER)],
                         [], s.orders())


class TestRotateHandoff(unittest.TestCase):
    """Обрыв посреди передачи хвоста (DK-662). Хвост пишется файлом до строки
    журнала, строку mark дописывает только успешная запись: пока реестр не
    назвал адрес новой сессии, строки нет, а дела уже лежат на диске."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-handoff-")
        os.makedirs(os.path.join(self.root, ".devkit"))
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))
        self.pipe.sid = SID

    def tearDown(self):
        shutil.rmtree(self.root, ignore_errors=True)

    def tail(self):
        path = self.pipe.rotate_tail()
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write("хвост: что сделано, что дальше, что выяснено\n")
        return path

    def test_tail_survives_the_unnamed_new_session(self):
        # Голова дописала хвост, реестр промолчал об адресе новой сессии:
        # строка журнала не пишется, файл хвоста остаётся лежать, адрес
        # мёртвой сессии обнуляется.
        self.tail()
        self.pipe.rotate_ask = time.time()
        self.pipe.drop_head = unittest.mock.Mock()
        self.pipe.raise_head = unittest.mock.Mock()
        self.pipe.wait_session = lambda: ""
        self.pipe.head_alive = lambda: True
        self.pipe.rotate_note = unittest.mock.Mock()
        self.pipe.say = unittest.mock.Mock()
        self.assertEqual(self.pipe.rotate(), "без адреса")
        self.assertEqual(self.pipe.sid, "", "адрес мёртвой сессии остался жить")
        self.assertTrue(os.path.isfile(self.pipe.rotate_tail()),
                        "дела потеряны вместе со строкой журнала")
        self.pipe.rotate_note.assert_not_called()
        said = " ".join(str(c) for c in self.pipe.say.call_args_list)
        self.assertIn("строка журнала не записана", said)

    def test_unnamed_new_session_gets_no_second_order(self):
        # Стык rotate()->run_live: реестр промолчал об адресе новой сессии, а
        # голова уже поднята с вводной хвоста. Повторный заказ поверх вводной
        # слать нельзя, и run_live его не шлёт: ротация без адреса это смена
        # сессии, а не повод для обычного продолжения.
        self.tail()
        self.pipe.rotate_ask = time.time()
        self.pipe.preflight = lambda: "in-progress"
        self.pipe.raise_head = unittest.mock.Mock()
        self.pipe.wait_session = unittest.mock.Mock(side_effect=[SID, ""])
        self.pipe.head_alive = lambda: True
        self.pipe.wait_turn = unittest.mock.Mock(side_effect=["конец", SystemExit(0)])
        self.pipe.show = lambda: "in-progress\n"
        self.pipe.status = lambda said: "in-progress"
        self.pipe.busy = lambda: []
        self.pipe.shells = lambda: []
        self.pipe.held = lambda n, after: 0
        self.pipe.open_ask = lambda: False
        self.pipe.duty = lambda: False
        self.pipe.waits_user = lambda told, after: False
        self.pipe.hands_over = lambda told, after: False
        self.pipe.taken = lambda: False
        self.pipe.pause = lambda: 0
        self.pipe.send_order = unittest.mock.Mock(return_value=True)
        self.pipe.rotate_note = unittest.mock.Mock()
        self.pipe.drop_head = unittest.mock.Mock()
        self.pipe.say = unittest.mock.Mock()
        self.pipe.log = unittest.mock.Mock()
        with self.assertRaises(SystemExit):
            self.pipe.run_live()
        self.pipe.send_order.assert_not_called()
        self.assertEqual(self.pipe.sid, "")
        self.pipe.rotate_note.assert_not_called()
        # Вводная хвоста ушла подъёмом новой головы, а не заказом прохода.
        self.assertEqual(self.pipe.raise_head.call_count, 2,
                         self.pipe.raise_head.call_args_list)

    def test_mark_follows_the_fresh_tail(self):
        # Строка журнала идёт после файла хвоста и после того, как новый
        # адрес известен: mark зовётся с парой адресов, хвост к этому
        # моменту уже лежит на диске.
        path = self.tail()
        self.pipe.rotate_ask = time.time() - 1
        self.pipe.drop_head = unittest.mock.Mock()
        self.pipe.raise_head = unittest.mock.Mock()
        self.pipe.wait_session = lambda: SID2
        seen = []

        def note(old, new):
            seen.append((old, new, os.path.isfile(path)))

        self.pipe.rotate_note = note
        self.pipe.log = unittest.mock.Mock()
        self.pipe.say = unittest.mock.Mock()
        self.assertEqual(self.pipe.rotate(), "пересоздана")
        self.assertEqual(seen, [(SID, SID2, True)], seen)

    def test_stale_tail_is_not_marked(self):
        # Хвост прошлого запуска лежит на диске давно: свежести файла не
        # хватает, ротация откладывается, и mark не зовётся ни с какими
        # адресами.
        path = self.tail()
        old = time.time() - 3600
        os.utime(path, (old, old))
        self.pipe.rotate_ask = time.time()
        self.pipe.rotate_note = unittest.mock.Mock()
        self.pipe.say = unittest.mock.Mock()
        self.assertIsNone(self.pipe.rotate())
        self.pipe.rotate_note.assert_not_called()
        said = " ".join(str(c) for c in self.pipe.say.call_args_list)
        self.assertIn("хвост ротации не дописан", said)


class TestTier(unittest.TestCase):
    """Ярус модели проходов (DK-662): разворачивается в модель раскладкой
    машины один раз на прогон и едет флагом --model каждому проходу, а
    неизвестный ярус отказывает до первого сожжённого прохода."""

    def setUp(self):
        self.stands = []

    def tearDown(self):
        for s in self.stands:
            s.drop()

    def layout(self):
        return {"DEVKIT_TEST_HARNESS_JSON": json.dumps(
            {"default": "homecli", "harnesses": [
                {"name": "homecli", "models": [{"tier": "mini", "model": "steady-mini"}]}]})}

    def test_tier_names_the_model_of_every_pass(self):
        s = Stand(plan="работа|закрой")
        self.stands.append(s)
        got = s.run("--tier", "mini", extra=self.layout())
        self.assertEqual(got.returncode, 0, s.why(got))
        argv = s.lines("calls.argv")
        self.assertTrue(argv, argv)
        for line in argv:
            self.assertIn("--model steady-mini", line, line)

    def test_unknown_tier_refuses_before_the_first_pass(self):
        s = Stand(plan="закрой")
        self.stands.append(s)
        got = s.run("--tier", "mega", extra=self.layout())
        self.assertEqual(got.returncode, 2, s.why(got))
        self.assertIn("яруса mega у подписки homecli нет", got.stderr, got.stderr)
        self.assertEqual(s.orders(), [], s.orders())


# Стаб agentctl для условий «слита» и «закрыта»: код выхода берётся из файла
# стенда, вызов дописывается рядом. Так проверяется договор оболочки с
# утилитой без сборки go: 0 пришло, 1 ещё нет, прочее проверить нечем.
AGENTCTL_STUB = r'''#!/usr/bin/env python3
import os
import sys

state = os.environ["DEVKIT_TEST_AGENTCTL"]
with open(state, encoding="utf-8") as f:
    code = int(f.read().strip() or "2")
with open(state + ".calls", "a", encoding="utf-8") as f:
    f.write(" ".join(sys.argv[1:]) + "\n")
if code == 2:
    sys.stderr.write("ошибка: проверить нечем\n")
else:
    sys.stdout.write("ответ %d\n" % code)
sys.exit(code)
'''

REPO = os.path.normpath(os.path.join(HERE, "..", "..", ".."))


def git_t(root, *args):
    """git стенда мимо глобального конфига машины: хуки devkit отбили бы
    коммит кода без теста, а подпись спросила бы ключ."""
    env = dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
    p = subprocess.run(["git", "-C", root, "-c", "user.name=t", "-c", "user.email=t@t",
                        "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.devnull]
                       + list(args), capture_output=True, text=True, env=env)
    if p.returncode != 0:
        raise AssertionError("git %s: %s" % (" ".join(args), p.stderr))
    return p.stdout.strip()


def stamp(secs):
    """Время отметки через secs секунд от текущего момента."""
    return time.strftime(task_run.WAIT_STAMP, time.localtime(time.time() + secs))


class WaitStand(unittest.TestCase):
    """Общий корень стендов ожидания: временный проект с обвязкой .devkit,
    каталог отметок и окружение, которое тест вправе подменять."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-kinds-")
        os.makedirs(os.path.join(self.root, ".devkit"))
        self.saved = dict(os.environ)
        os.environ[task_run.WAITS_ENV] = self.root
        os.environ[task_run.WATCH_ENV] = "0"
        # Харнес стенд берёт умолчанием: DEVKIT_HARNESS машины прогонщика
        # подводит потолок срока к профилю, которого в подменённом каталоге
        # профилей стенда нет.
        os.environ[task_run.HARNESS_ENV] = ""

    def tearDown(self):
        os.environ.clear()
        os.environ.update(self.saved)
        shutil.rmtree(self.root, ignore_errors=True)

    def pipe(self):
        return task_run.Pipeline(task_run.parse_args(["DK-1", "-C", self.root, "--", "claude"]))

    def journal(self):
        try:
            with open(os.path.join(self.root, ".devkit", "log"), encoding="utf-8") as f:
                return f.read().splitlines()
        except OSError:
            return []


class TestWaitKinds(WaitStand):
    """Новые условия DK-930: конец процесса и час оболочка проверяет сама,
    «слита» и «закрыта» спрашивает у agentctl, а потолок срока берёт из
    профиля харнеса."""

    def setUp(self):
        super().setUp()
        self.bin = os.path.join(self.root, "bin")
        os.makedirs(self.bin)
        stub = os.path.join(self.bin, "agentctl")
        with open(stub, "w", encoding="utf-8") as f:
            f.write(AGENTCTL_STUB)
        os.chmod(stub, 0o755)
        self.answer = os.path.join(self.root, "answer")
        os.environ["DEVKIT_TEST_AGENTCTL"] = self.answer
        os.environ["PATH"] = self.bin + os.pathsep + self.saved.get("PATH", "")

    def say(self, code):
        with open(self.answer, "w", encoding="utf-8") as f:
            f.write(str(code))

    def test_process_death_is_the_event(self):
        p = subprocess.Popen(["sleep", "30"])
        self.addCleanup(p.wait)
        pipe = self.pipe()
        mark = {"kind": "процесс", "target": str(p.pid)}
        self.assertFalse(pipe.wait_done(mark), "живой процесс сочтён кончившимся")
        p.kill()
        p.wait()
        self.assertTrue(pipe.wait_done(mark), "кончившийся процесс сочтён живым")

    @loadmark.wall_clock
    def test_zombie_is_the_event(self):
        # Процесс вышел, а родитель его ещё не прибрал. Сигнал 0 такой процесс
        # принимает, и без спроса у ps ожидание стояло бы до срока. Исход
        # держится на пятисекундном опросе стенного времени (DK-1230).
        p = subprocess.Popen(["true"])
        self.addCleanup(p.wait)
        pipe, end = self.pipe(), time.time() + 5
        mark = {"kind": "процесс", "target": str(p.pid)}
        while time.time() < end and not pipe.wait_done(mark):
            time.sleep(0.02)
        self.assertTrue(pipe.wait_done(mark), "неприбранный процесс считается живым")

    def test_hour_is_the_event(self):
        pipe = self.pipe()
        self.assertTrue(pipe.wait_done({"kind": "час", "target": stamp(-1)}))
        self.assertFalse(pipe.wait_done({"kind": "час", "target": stamp(60)}))

    def test_asked_kinds_follow_agentctl(self):
        pipe = self.pipe()
        mark = {"kind": "слита", "target": "DK-2"}
        self.say(1)
        self.assertFalse(pipe.wait_done(mark))
        self.say(0)
        self.assertTrue(pipe.wait_done(mark))
        self.assertTrue(pipe.wait_done({"kind": "закрыта", "target": "DK-2"}))
        with open(self.answer + ".calls", encoding="utf-8") as f:
            calls = f.read().splitlines()
        self.assertEqual(calls[0], "wait DK-1 слита DK-2 --check -C " + self.root)
        self.assertIn("wait DK-1 закрыта DK-2 --check -C " + self.root, calls)

    def test_blind_check_is_named_once(self):
        # Проверить нечем: старый agentctl без --check, сломанный git. Ожидание
        # кончится сроком, а человек узнаёт о слепоте одной строкой журнала на
        # отметку, а не строкой на каждый шаг ожидания.
        pipe = self.pipe()
        self.say(2)
        mark = {"kind": "слита", "target": "DK-2"}
        self.assertFalse(pipe.wait_done(mark))
        self.assertFalse(pipe.wait_done(mark))
        told = [l for l in self.journal() if "не проверено" in l]
        self.assertEqual(len(told), 1, self.journal())
        self.assertIn("проверить нечем", told[0])

    def test_missing_agentctl_is_named(self):
        os.environ["PATH"] = os.path.join(self.root, "пусто")
        pipe = self.pipe()
        self.assertFalse(pipe.wait_done({"kind": "закрыта", "target": "DK-2"}))
        self.assertTrue([l for l in self.journal() if "не проверено" in l], self.journal())

    def test_new_kinds_are_taken(self):
        pipe = self.pipe()
        for kind in ("слита", "закрыта", "процесс", "час"):
            body = {"task": "DK-1", "session": SID, "kind": kind, "target": "DK-2",
                    "since": stamp(0), "until": stamp(60), "note": ""}
            with open(os.path.join(self.root, "DK-1.json"), "w", encoding="utf-8") as f:
                json.dump(body, f, ensure_ascii=False)
            self.assertTrue(pipe.wait_mark(), "отметка с условием %s не взята" % kind)
        self.assertEqual([l for l in self.journal() if "незнакомым" in l], [])

    def profile(self, head):
        """Каталог профилей с одним claude-code, секция [head] как задана."""
        harness = os.path.join(self.root, "harness")
        os.makedirs(harness, exist_ok=True)
        path = os.path.join(harness, "claude-code.toml")
        with open(path, "w", encoding="utf-8") as f:
            f.write('[detect]\n\n[head]\nclient = ["claude"]\n' + head)
        # Имя профиля стенд держит своим ключом: default машинного слоя в
        # чужом окружении отдаёт чужое имя, и wait_cap стенда не читается.
        os.environ[task_run.HARNESS_ENV] = "claude-code"
        patch = unittest.mock.patch.object(task_run, "HARNESS_DIR", harness)
        patch.start()
        self.addCleanup(patch.stop)
        return path

    def test_cap_comes_from_the_profile(self):
        path = self.profile('wait_cap = "30m"\n')
        pipe = self.pipe()
        body = {"task": "DK-1", "session": SID, "kind": "срок", "target": "",
                "since": stamp(0), "until": stamp(45 * 60), "note": ""}
        with open(os.path.join(self.root, "DK-1.json"), "w", encoding="utf-8") as f:
            json.dump(body, f, ensure_ascii=False)
        self.assertIsNone(pipe.wait_mark())
        told = [l for l in self.journal() if "больше потолка" in l]
        self.assertTrue(told, self.journal())
        self.assertIn("30m", told[0])
        self.assertIn(path, told[0])
        body["until"] = stamp(20 * 60)
        with open(os.path.join(self.root, "DK-1.json"), "w", encoding="utf-8") as f:
            json.dump(body, f, ensure_ascii=False)
        self.assertTrue(pipe.wait_mark(), "срок под потолком профиля не взят")

    def test_cap_defaults_without_the_key(self):
        self.profile("")
        pipe = self.pipe()
        self.assertEqual(pipe.wait_cap, 2 * 60 * 60)
        self.assertIn("умолчание", pipe.wait_cap_from)

    def test_broken_cap_stops_the_shell(self):
        # Молча подменённый потолок неотличим от настоящего, поэтому кривое
        # значение останавливает оболочку до первого прохода.
        self.profile('wait_cap = "два часа"\n')
        with unittest.mock.patch("sys.stderr", new_callable=io.StringIO) as err:
            with self.assertRaises(SystemExit):
                self.pipe()
        self.assertIn("wait_cap", err.getvalue())

    # regcheck:test-begin
    def test_stand_pins_harness_env(self):
        # Прогонщик тестов несёт DEVKIT_HARNESS машины: без замка в раскладке
        # стенд ожидания подводит потолок срока к чужому профилю, которого в
        # его каталоге профилей нет.
        os.environ[task_run.HARNESS_ENV] = "glm-code"
        case = WaitStand("setUp")
        case.setUp()
        self.addCleanup(shutil.rmtree, case.root, True)
        self.assertEqual(os.environ[task_run.HARNESS_ENV], "")
    # regcheck:test-end

    def test_parse_span(self):
        cases = {"90s": 90, "10m": 600, "1h30m": 5400, "2h": 7200,
                 "": None, "0s": None, "2д": None, "1.5h": None}
        for text, want in cases.items():
            self.assertEqual(task_run.parse_span(text), want, text)


class TestWaitEvents(WaitStand):
    """Оболочка выходит из ожидания по событию раньше срока. Стенд это
    синтетическая доска во временном git и настоящий agentctl, собранный из
    дерева: признак «слита» проверяется тем кодом, каким его считают утилиты."""

    @classmethod
    def setUpClass(cls):
        if not shutil.which("go"):
            raise unittest.SkipTest("go на машине нет, настоящий agentctl не собрать")
        cls.bin = tempfile.mkdtemp(prefix="task-run-agentctl-")
        p = subprocess.run(["go", "build", "-o", os.path.join(cls.bin, "agentctl"), "."],
                           cwd=os.path.join(REPO, "tools", "agentctl"),
                           env=dict(os.environ, GOWORK="off"), capture_output=True, text=True)
        if p.returncode != 0:
            raise AssertionError("agentctl не собран: %s" % p.stderr)

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.bin, ignore_errors=True)

    def setUp(self):
        super().setUp()
        os.environ["PATH"] = self.bin + os.pathsep + self.saved.get("PATH", "")
        os.makedirs(os.path.join(self.root, "docs"))
        with open(os.path.join(self.root, "docs", "TASKS.md"), "w", encoding="utf-8") as f:
            f.write("# доска\n\n## In progress\n\n| ID | Задача | Тип | P | R | Цена | Ссылка |\n"
                    "|---|---|---|---|---|---|---|\n| DK-1 | голова | task | P2 | 1 | S | - |\n"
                    "| DK-2 | соседка | task | P2 | 1 | S | - |\n")
        with open(os.path.join(self.root, "docs", "TASKS-archive.md"), "w", encoding="utf-8") as f:
            f.write(self.ARCHIVE)
        with open(os.path.join(self.root, ".gitignore"), "w", encoding="utf-8") as f:
            f.write(".devkit/\n*.json\n")
        git_t(self.root, "init", "-q", "-b", "main")
        git_t(self.root, "add", "-A")
        git_t(self.root, "commit", "-q", "-m", "docs(tasks): доска")

    ARCHIVE = "# сделано\n\n| ID | Задача | Тип | P | Закрыто | Ссылка |\n|---|---|---|---|---|---|\n"

    def held(self, mark, event, after=0.5):
        """Ждать отметку оболочкой, пока событие придёт через after секунд.
        Возврат это исход ожидания и сколько оно длилось."""
        timer = threading.Timer(after, event)
        timer.start()
        self.addCleanup(timer.cancel)
        pipe, started = self.pipe(), time.time()
        why = pipe.hold(mark)
        return why, time.time() - started

    @loadmark.wall_clock
    def test_merge_ends_the_wait(self):
        # Исход держится на верхней границе стенного времени ожидания, а не
        # на логике (DK-1230).
        git_t(self.root, "switch", "-q", "-c", "dk-2")
        with open(os.path.join(self.root, "code.go"), "w", encoding="utf-8") as f:
            f.write("package x\n")
        git_t(self.root, "add", "code.go")
        git_t(self.root, "commit", "-q", "-m", "feat: DK-2 код")
        git_t(self.root, "switch", "-q", "main")

        def merge():
            git_t(self.root, "merge", "-q", "--no-ff", "-m", "Merge branch dk-2", "dk-2")
            git_t(self.root, "branch", "-q", "-D", "dk-2")

        why, took = self.held({"kind": "слита", "target": "DK-2", "until": stamp(60)}, merge)
        self.assertEqual(why, task_run.WAIT_EVENT)
        self.assertLess(took, 30)

    @loadmark.wall_clock
    def test_close_ends_the_wait(self):
        # Тот же срок стенного времени, что у test_merge_ends_the_wait.
        def close():
            with open(os.path.join(self.root, "docs", "TASKS-archive.md"), "a", encoding="utf-8") as f:
                f.write("| DK-2 | соседка | task | P2 | 2026-09-11 | - |\n")

        why, took = self.held({"kind": "закрыта", "target": "DK-2", "until": stamp(60)}, close)
        self.assertEqual(why, task_run.WAIT_EVENT)
        self.assertLess(took, 30)

    @loadmark.wall_clock
    def test_process_death_ends_the_wait(self):
        # Тот же срок стенного времени, что у test_merge_ends_the_wait.
        p = subprocess.Popen(["sleep", "30"])
        self.addCleanup(p.wait)
        why, took = self.held({"kind": "процесс", "target": str(p.pid), "until": stamp(60)}, p.kill)
        self.assertEqual(why, task_run.WAIT_EVENT)
        self.assertLess(took, 30)

    @loadmark.wall_clock
    def test_hour_ends_the_wait(self):
        # Тот же срок стенного времени, что у test_merge_ends_the_wait.
        at = stamp(1)
        why, took = self.held({"kind": "час", "target": at, "until": at}, lambda: None)
        self.assertEqual(why, task_run.WAIT_EVENT)
        self.assertLess(took, 30)

    def test_hour_beats_the_deadline_on_the_same_instant(self):
        # Час и срок назначены на один момент. Часы тикают между двумя
        # проверками цикла ожидания, и раньше событие оказывалось «до», а срок
        # «после»: ожидание по часу изредка кончалось сроком, и на этом
        # краснела сборка (DK-971). Момент теперь один на оба вопроса.
        at = stamp(0)
        pipe = self.pipe()
        edge = pipe.when(at)
        ticks = iter([edge - 0.001, edge + 0.001, edge + 0.002, edge + 0.003])
        with unittest.mock.patch("time.time", lambda: next(ticks)), \
                unittest.mock.patch("time.sleep", lambda *_: None):
            why = pipe.hold({"kind": "час", "target": at, "until": at})
        self.assertEqual(why, task_run.WAIT_EVENT)

    def test_no_event_waits_the_deadline(self):
        why, _ = self.held({"kind": "слита", "target": "DK-2", "until": stamp(2)}, lambda: None)
        self.assertEqual(why, task_run.WAIT_OVER)

    def runs(self):
        """Запись этапов задачи с диска. Кладёт её go-сторона в ~/.devkit/runs,
        и стенд читает тот же файл, каким её читают дашборд и taskctl."""
        found = glob.glob(os.path.join(self.root, ".devkit", "runs", "*.run"))
        self.assertEqual(len(found), 1, found)
        with open(found[0], encoding="utf-8") as f:
            return [l for l in f.read().splitlines() if l.startswith("этап =")]

    def order(self, kind, target):
        """Отметка ожидания и этап записи руками утилиты, а не стенда: поля
        отметки и вид этапа обязаны сойтись у писателя с закрывателем."""
        p = subprocess.run(["agentctl", "wait", "DK-1", kind, target,
                            "--until", "1m", "-C", self.root],
                           capture_output=True, text=True)
        self.assertEqual(p.returncode, 0, p.stderr)

    @loadmark.wall_clock
    def test_wait_end_closes_the_stage(self):
        # Предмет DK-1193. Отметку ожидания кладёт agentctl wait, а этап «ждёт
        # события» в записи задачи до этой правки не закрывал никто: у DK-920
        # строка доски шесть часов говорила «ждёт события», пока шло ревью.
        # Конец условия видит одна оболочка, и она же называет конец записи.
        # Оболочка поднята до отметки. Отметка старше оболочки считается
        # оставшейся от прошлого запуска, и проход её не ждёт, а на загруженной
        # машине секунда между agentctl wait и подъёмом оболочки кончалась
        # (пустая строка вместо события в полных прогонах 2026-11-12).
        # Процесс прибран синхронно, hold опрашивает событие в цикле, и момент
        # смерти в гонке не участвует.
        os.environ["HOME"] = self.root
        pipe = self.pipe()
        p = subprocess.Popen(["sleep", "30"])
        self.addCleanup(p.wait)
        self.order("процесс", str(p.pid))
        opened = self.runs()
        self.assertEqual(len(opened), 1, opened)
        self.assertIn("ждёт события", opened[0])
        self.assertEqual(opened[0].split("|")[4].strip(), "", opened[0])

        p.kill()
        p.wait()
        self.assertEqual(pipe.held(1, "In progress"), task_run.WAIT_EVENT)

        closed = self.runs()
        self.assertEqual(len(closed), 1, closed)
        self.assertNotEqual(closed[0].split("|")[4].strip(), "", closed[0])
        self.assertIn("ожидание кончилось: " + task_run.WAIT_EVENT, closed[0])


class TestWaitMark(unittest.TestCase):
    """Отметка машинного ожидания: что оболочка из неё берёт и чего не берёт.
    Отметку пишет `agentctl wait`, снимать её за исполнителя оболочка не
    берётся, и потому отработанное и просроченное она отсеивает сама."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-wait-")
        # Обвязка проекта: без неё оболочке некуда писать журнал утилит, а
        # незнакомое условие проверяется как раз строкой в нём.
        os.makedirs(os.path.join(self.root, ".devkit"))
        os.environ[task_run.WAITS_ENV] = self.root
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))

    def tearDown(self):
        os.environ.pop(task_run.WAITS_ENV, None)
        shutil.rmtree(self.root, ignore_errors=True)

    def mark(self, kind="срок", target="", since=0, until=60):
        """Запись ожидания теми же полями, какими её кладёт agentctl wait.
        Времена считаются от текущего момента: срок вперёд, отметка назад."""
        stamp = "%Y-%m-%dT%H:%M:%S"
        now = time.time()
        body = {"task": "DK-1", "session": SID, "kind": kind, "target": target,
                "since": time.strftime(stamp, time.localtime(now + since)),
                "until": time.strftime(stamp, time.localtime(now + until)),
                "note": "жду соседа"}
        with open(os.path.join(self.root, "DK-1.json"), "w", encoding="utf-8") as f:
            json.dump(body, f, ensure_ascii=False)

    def test_fresh_mark_is_taken(self):
        self.mark()
        got = self.pipe.wait_mark()
        self.assertTrue(got, "свежая отметка не взята")
        self.assertIn("жду соседа", self.pipe.wait_what(got))

    def test_handoff_peek_does_not_consume_wait_for_held(self):
        self.mark()
        self.assertTrue(self.pipe.wait_mark(consume=False))
        self.assertTrue(self.pipe.wait_mark())
        self.assertIsNone(self.pipe.wait_mark())

    def test_mark_is_taken_once(self):
        # Запись остаётся лежать после ожидания, и второй раз оболочка по ней
        # вставать не должна: иначе один отбитый merge держал бы конвейер до
        # срока на каждом следующем проходе.
        self.mark()
        self.assertTrue(self.pipe.wait_mark())
        self.assertIsNone(self.pipe.wait_mark())

    def shut(self):
        """Подменённый закрыватель записи: настоящий зовёт agentctl, а тут
        проверяется, что оболочка его позвала и с каким исходом."""
        return unittest.mock.patch.object(self.pipe, "wait_shut")

    def test_old_mark_is_not_a_wait(self):
        # Отметка старше самой оболочки осталась от прошлого запуска конвейера.
        self.mark(since=-3600)
        with self.shut():
            self.assertIsNone(self.pipe.wait_mark())

    def test_expired_mark_is_not_a_wait(self):
        self.mark(until=-1)
        with self.shut():
            self.assertIsNone(self.pipe.wait_mark())

    def test_expired_mark_closes_the_stage(self):
        # Замечание ревью DK-1193. По отметке с истёкшим сроком оболочка не
        # встаёт вовсе, а запись этапа под ней оставалась открытой и держала тот
        # самый симптом: строка доски говорила «ждёт события» поверх работы.
        self.mark(until=-1)
        with self.shut() as shut:
            self.assertIsNone(self.pipe.wait_mark())
        shut.assert_called_once_with(task_run.WAIT_OVER)

    def test_stale_mark_closes_the_stage_once(self):
        # Отметка прошлого запуска лежит на диске и после закрытия записи, и
        # второй проход по ней закрытия не повторяет.
        self.mark(since=-3600)
        with self.shut() as shut:
            self.assertIsNone(self.pipe.wait_mark())
        shut.assert_called_once_with(task_run.WAIT_STALE)
        with self.shut() as again:
            self.assertIsNone(self.pipe.wait_mark())
        again.assert_not_called()

    def test_mark_over_the_cap_is_not_a_wait(self):
        # Потолок в два часа держит и agentctl wait, и оболочка. Запись,
        # положенную мимо утилиты, оболочка иначе отработала бы до срока, и
        # окно простояло бы полдня без единого заказа.
        self.mark(until=3 * 60 * 60)
        self.assertIsNone(self.pipe.wait_mark())
        told = [l for l in self.journal() if "больше потолка" in l]
        self.assertTrue(told, self.journal())

    def test_unknown_condition_is_named_aloud(self):
        # Условие, которого оболочка не знает, проверить нечем. Ждать по нему
        # вслепую значит встать до срока неизвестно на чём, и молчать тут
        # нельзя: проход считается обычным, а строка уходит в журнал.
        self.mark(kind="погода")
        self.assertIsNone(self.pipe.wait_mark())
        told = [l for l in self.journal() if "незнакомым условием" in l]
        self.assertTrue(told, self.journal())

    def test_missing_mark_is_no_wait(self):
        self.assertIsNone(self.pipe.wait_mark())

    def test_broken_mark_is_no_wait(self):
        with open(os.path.join(self.root, "DK-1.json"), "w", encoding="utf-8") as f:
            f.write("{половина записи")
        self.assertIsNone(self.pipe.wait_mark())

    def test_here_and_gone_read_the_path(self):
        path = os.path.join(self.root, "сигнал")
        self.assertFalse(self.pipe.wait_done({"kind": "есть", "target": path}))
        self.assertTrue(self.pipe.wait_done({"kind": "нет", "target": path}))
        with open(path, "w", encoding="utf-8") as f:
            f.write("пришло")
        self.assertTrue(self.pipe.wait_done({"kind": "есть", "target": path}))
        self.assertFalse(self.pipe.wait_done({"kind": "нет", "target": path}))

    def test_timer_has_no_event(self):
        self.assertFalse(self.pipe.wait_done({"kind": "срок", "target": ""}))

    def test_clean_tree_is_the_event(self):
        # Так ждут соседа: слияние отбивается грязным деревом, и ждать
        # приходится его коммита (DK-893).
        tree = os.path.join(self.root, "дерево")
        os.makedirs(tree)
        subprocess.run(["git", "init", "-q", tree], capture_output=True)
        self.assertTrue(self.pipe.tree_clean(tree))
        with open(os.path.join(tree, "доска"), "w", encoding="utf-8") as f:
            f.write("правка соседа")
        self.assertFalse(self.pipe.tree_clean(tree))

    def test_tree_without_git_is_not_clean(self):
        # Ошибка git тут значит не чистоту, а неизвестность: ожидание кончится
        # сроком, а не мнимым событием.
        self.assertFalse(self.pipe.tree_clean(os.path.join(self.root, "нет-такого")))

    def journal(self):
        path = os.path.join(self.root, ".devkit", "log")
        if not os.path.isfile(path):
            return []
        with open(path, encoding="utf-8") as f:
            return [l.rstrip("\n") for l in f if l.strip() != ""]


class TestBusy(unittest.TestCase):
    """Живая работа сессии по реестру сторожа. Разряды разбираются порознь:
    субагент назван видом, фоновая команда командной строкой."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-busy-")
        os.environ[task_run.AGENTS_ENV] = self.root
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))
        self.pipe.sid = SID

    def tearDown(self):
        os.environ.pop(task_run.AGENTS_ENV, None)
        shutil.rmtree(self.root, ignore_errors=True)

    def registry(self, agents):
        with open(os.path.join(self.root, SID + ".json"), "w", encoding="utf-8") as f:
            json.dump({"session": SID, "updated": 0, "agents": agents}, f, ensure_ascii=False)

    def test_live_subagent_counts(self):
        self.registry({"a1": {"type": "exec-high", "state": "running", "job": "subagent"}})
        self.assertEqual(self.pipe.busy(), ["exec-high"])

    def test_old_entry_without_a_kind_counts_as_a_subagent(self):
        # Записи, сделанные до разряда команд, все до одной про субагентов.
        self.registry({"a1": {"type": "exec-high", "state": "running"}})
        self.assertEqual(self.pipe.busy(), ["exec-high"])

    def test_live_command_is_not_a_subagent(self):
        self.registry({"b1": {"type": "", "state": "running", "job": "shell",
                              "command": "shipctl merge DK-1"}})
        self.assertEqual(self.pipe.busy(), [])
        self.assertEqual(self.pipe.shells(), ["shipctl merge DK-1"])

    def test_finished_command_is_not_counted(self):
        self.registry({"b1": {"type": "", "state": "done", "job": "shell",
                              "command": "shipctl merge DK-1"}})
        self.assertEqual(self.pipe.shells(), [])

    def test_long_command_is_cut(self):
        # Команда с путями заняла бы строку журнала целиком, а узнаётся она по
        # началу.
        self.registry({"b1": {"type": "", "state": "running", "job": "shell",
                              "command": "shipctl merge DK-1 " + "x" * 200}})
        got = self.pipe.shells()
        self.assertEqual(len(got[0]), task_run.SHELL_CUT + 3, got)
        self.assertTrue(got[0].startswith("shipctl merge DK-1 "), got)

    def test_subagent_does_not_show_up_among_commands(self):
        self.registry({"a1": {"type": "exec-high", "state": "running", "job": "subagent"}})
        self.assertEqual(self.pipe.shells(), [])


class TestJournal(unittest.TestCase):
    """Чтение общего журнала: своя строка узнаётся по себе самой, и второй раз
    оболочка её не читает."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-journal-")
        self.path = os.path.join(self.root, "turns.log")
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))
        self.pipe.sid = SID

    def tearDown(self):
        shutil.rmtree(self.root, ignore_errors=True)

    def write(self, *lines):
        with open(self.path, "a", encoding="utf-8") as f:
            for l in lines:
                f.write(l + "\n")

    def turn(self, word, when="2026-09-03T12:00:00"):
        return "%s сессия %s ход %s повод - дерево /tmp" % (when, SID[:8], word)

    def read(self, seen):
        return self.pipe.fresh(self.path, seen, self.pipe.own_mark)

    def test_own_marks_are_read_once(self):
        self.write(self.turn("кончен"), "2026-09-03T12:00:00 сессия ffff0001 ход кончен повод - дерево /tmp")
        got, seen = self.read({})
        self.assertEqual(len(got), 1, got)
        self.assertEqual(self.read(seen)[0], [], "своя отметка прочиталась второй раз")

    def test_garbage_secs_names_the_variable(self):
        # Ревью DK-1694: опечатка в сроке обязана отличаться от задуманной
        # паузы. Guardian у своих интервалов мусор отклоняет с именем
        # переменной (DK-1691), и срок task-run называет себя в журнал тем же
        # порядком, оставаясь на умолчании. Пустое значение это незаданный
        # срок, и строки в журнале у него нет.
        self.pipe.log = unittest.mock.Mock()
        os.environ["DEVKIT_TEST_DEAD_SECONDS"] = "минута"
        self.addCleanup(os.environ.pop, "DEVKIT_TEST_DEAD_SECONDS", None)
        self.assertEqual(self.pipe.secs("DEVKIT_TEST_DEAD_SECONDS", 30), 30)
        said = " ".join(str(c) for c in self.pipe.log.call_args_list)
        self.assertIn("DEVKIT_TEST_DEAD_SECONDS", said)
        self.assertIn("30", said)
        os.environ["DEVKIT_TEST_DEAD_SECONDS"] = "5"
        self.assertEqual(self.pipe.secs("DEVKIT_TEST_DEAD_SECONDS", 30), 5)
        self.pipe.log.assert_called_once()
        self.assertEqual(self.pipe.secs("DEVKIT_TEST_DEAD_SECONDS_UNSET", 30), 30)
        self.pipe.log.assert_called_once()

    def test_trimmed_journal_gives_nothing_new(self):
        # Рез журнала это перезапись файла последними строками. Читатель со
        # смещением брал такой файл сначала и возвращал уже прочитанное.
        self.write(self.turn("кончен"))
        _, seen = self.read({})
        with open(self.path, encoding="utf-8") as f:
            tail = f.readlines()
        with open(self.path, "w", encoding="utf-8") as f:
            f.writelines(tail)
        self.assertEqual(self.read(seen)[0], [], "усушка вернула прочитанную отметку")

    def test_two_marks_in_one_second_are_two_marks(self):
        # Время харнес пишет до секунды, и мгновенно отбитый ход даёт две
        # дословно одинаковых строки. Память множеством считала бы их одной.
        self.write(self.turn("кончен"), self.turn("кончен"))
        got, seen = self.read({})
        self.assertEqual(len(got), 2, got)
        self.assertEqual(self.read(seen)[0], [], got)

    def test_unfinished_line_waits_for_its_newline(self):
        # Рез переписывает файл целиком, и чтение попадает на середину записи.
        with open(self.path, "w", encoding="utf-8") as f:
            f.write(self.turn("кончен"))
        self.assertEqual(self.read({})[0], [], "обрывок прочитан как отметка")
        self.write("")
        self.assertEqual(len(self.read({})[0]), 1)

    def test_missing_journal_keeps_the_memory(self):
        self.write(self.turn("кончен"))
        _, seen = self.read({})
        os.remove(self.path)
        got, after = self.read(seen)
        self.assertEqual(got, [])
        self.assertEqual(after, seen, "память забылась на пропавшем журнале")


class TestLock(unittest.TestCase):
    """Замок головы задачи (DK-931): вторая оболочка по той же задаче не
    встаёт, замок от команды подъёма принимается, свой снимается на выходе.
    Строка стоит в архиве, и оболочка кончается штатно на первом же взгляде
    на доску: голова тут не нужна, проверяется только замок."""

    def setUp(self):
        self.stand = Stand(sect="архиве")
        self.addCleanup(self.stand.drop)
        self.lock = os.path.join(self.stand.root, ".devkit", "task-DK-1.lock")

    def hold(self, pid):
        os.makedirs(self.lock, exist_ok=True)
        with open(os.path.join(self.lock, "pid"), "w", encoding="utf-8") as f:
            f.write("%d\n" % pid)

    def live(self):
        p = subprocess.Popen(["sleep", "30"])
        self.addCleanup(p.wait)
        self.addCleanup(p.kill)
        return p.pid

    def test_busy_lock_stops_with_code_3(self):
        self.hold(self.live())
        got = self.stand.run()
        self.assertEqual(got.returncode, 3, got.stderr)
        self.assertIn("уже поднята", got.stderr)
        self.assertEqual(self.stand.orders(), [], "голова поднята поверх занятого замка")
        self.assertTrue(os.path.isdir(self.lock), "чужой замок снят")

    def test_lock_from_the_raise_command_is_taken_over(self):
        owner = self.live()
        self.hold(owner)
        got = self.stand.run(extra={"DEVKIT_TASK_LOCK_FROM": str(owner)})
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertFalse(os.path.exists(self.lock), "принятый замок не снят на выходе")

    def test_dead_owner_is_retaken(self):
        dead = subprocess.Popen(["true"])
        dead.wait()
        self.hold(dead.pid)
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertFalse(os.path.exists(self.lock))

    def test_frozen_owner_is_retaken(self):
        # Живой pid без признаков жизни держал бы замок вечно (DK-1454):
        # замерзшего владельца замок не защищает, и вторая голова встаёт.
        self.hold(self.live())
        old = time.time() - 3 * 60 * 60
        os.utime(os.path.join(self.lock, "pid"), (old, old))
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertFalse(os.path.exists(self.lock))

    def test_working_beat_keeps_the_lock(self):
        # Обратная сторона того же правила: владелец со свежей отметкой жизни
        # занят по-настоящему, и поверх него вторая голова не встаёт.
        self.hold(self.live())
        open(os.path.join(self.lock, task_run.BEAT_NAME), "w",
             encoding="utf-8").close()
        got = self.stand.run()
        self.assertEqual(got.returncode, 3, got.stderr)
        self.assertTrue(os.path.isdir(self.lock), "чужой замок снят")

    def test_own_lock_is_released(self):
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertFalse(os.path.exists(self.lock), "свой замок остался после стопа")


class TestProfileClient(unittest.TestCase):
    """Клиент головы без хвоста после `--` берётся из профиля харнеса: прибитой
    строки клиента в оболочке нет (DK-931)."""

    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="task-run-profile-")
        self.addCleanup(shutil.rmtree, self.tmp, True)
        patch = unittest.mock.patch.dict(os.environ, {"DEVKIT_HARNESS": ""})
        patch.start()
        self.addCleanup(patch.stop)
        task_run._asked_default = None
        self.addCleanup(setattr, task_run, "_asked_default", None)
        # Стаб agentctl на случай, когда машина несёт чужой default: без него
        # разбор имени уходит в живой машинный слой.
        self.stub_agentctl("claude-code")

    def stub_agentctl(self, default=None, body=None, script=None):
        """Стаб agentctl harness --json. default задаёт поле default живого
        ответа, body задаёт готовый stdout, script задаёт тело стаба целиком (отказ,
        не JSON, зависший ответ)."""
        if script is None:
            if body is None:
                body = json.dumps({"default": default or "", "source": "стенд",
                                   "harnesses": []}, ensure_ascii=False)
            # /bin/cat: у стенда PATH без системных каталогов, а стаб должен
            # отвечать и там.
            script = "#!/bin/sh\n/bin/cat <<'EOF'\n%s\nEOF\n" % body
        stub = os.path.join(self.tmp, "bin")
        os.makedirs(stub, exist_ok=True)
        path = os.path.join(stub, "agentctl")
        with open(path, "w", encoding="utf-8") as f:
            f.write(script)
        os.chmod(path, 0o755)
        patch = unittest.mock.patch.dict(
            os.environ, {"PATH": stub + os.pathsep + os.environ.get("PATH", "")})
        patch.start()
        self.addCleanup(patch.stop)

    def test_client_comes_from_the_profile(self):
        opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual(opts["client"], ["claude", "--permission-mode", "auto"])
        self.assertFalse(opts["headless"])

    def test_exit_turn_end_means_headless(self):
        with open(os.path.join(self.tmp, "x.toml"), "w", encoding="utf-8") as f:
            f.write('[head]\nclient = ["x", "--y"]\nturn_end = "exit"\n')
        with unittest.mock.patch.object(task_run, "HARNESS_DIR", self.tmp):
            os.environ["DEVKIT_HARNESS"] = "x"
            opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual((opts["client"], opts["headless"]), (["x", "--y"], True))

    def test_missing_profile_is_named(self):
        os.environ["DEVKIT_HARNESS"] = "нет-такого"
        err = io.StringIO()
        with unittest.mock.patch("sys.stderr", err), self.assertRaises(SystemExit) as got:
            task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual(got.exception.code, 2)
        self.assertIn("нет-такого.toml", err.getvalue())

    def test_client_follows_machine_default(self):
        # Предмет DK-1364: без имени и переменной профиль берёт default
        # машинного слоя у `agentctl harness --json`, а не хардкод claude-code.
        with open(os.path.join(self.tmp, "mimo.toml"), "w", encoding="utf-8") as f:
            f.write('[head]\nclient = ["mimo-client", "--flag"]\n')
        self.stub_agentctl("mimo")
        with unittest.mock.patch.object(task_run, "HARNESS_DIR", self.tmp):
            opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual(opts["client"], ["mimo-client", "--flag"])

    def test_cap_follows_machine_default(self):
        # Потолок ожидания читается тем же профилем, что и клиент (DK-1364).
        with open(os.path.join(self.tmp, "mimo.toml"), "w", encoding="utf-8") as f:
            f.write('[head]\nclient = ["mimo-client"]\nwait_cap = "30m"\n')
        self.stub_agentctl("mimo")
        with unittest.mock.patch.object(task_run, "HARNESS_DIR", self.tmp):
            span, _from = task_run.profile_cap()
        self.assertEqual(span, 30 * 60)

    def test_default_falls_back_without_agentctl(self):
        # Без agentctl в PATH остаётся прежний claude-code, и молча: fallback
        # тут штатный, а не след увода на другую подписку.
        err = io.StringIO()
        with unittest.mock.patch.dict(os.environ, {"PATH": self.tmp}), \
                unittest.mock.patch("sys.stderr", err):
            opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual(opts["client"], ["claude", "--permission-mode", "auto"])
        self.assertNotIn("agentctl", err.getvalue())

    def test_warns_when_agentctl_refuses(self):
        # Отказ живой утилиты не проглатывается: fallback на DEFAULT_HARNESS
        # со строкой в stderr (замечание 2 ревью DK-1364).
        self.stub_agentctl(script="#!/bin/sh\nexit 1\n")
        err = io.StringIO()
        with unittest.mock.patch("sys.stderr", err):
            opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertEqual(opts["client"], ["claude", "--permission-mode", "auto"])
        said = err.getvalue()
        self.assertIn("agentctl harness --json", said)
        self.assertIn("имя профиля", said)

    def test_warns_when_agentctl_answers_not_json(self):
        self.stub_agentctl(body="не json")
        err = io.StringIO()
        with unittest.mock.patch("sys.stderr", err):
            task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertIn("не JSON", err.getvalue())

    def test_times_out_on_hung_agentctl(self):
        # Зов agentctl идёт со сроком: подъём не висит на утилите
        # (замечание 1 ревью DK-1364). Стаб спит и после сна кладёт отметку
        # конца. Разбор обязан вернуться, пока стаб спит: отметки ещё нет.
        done = os.path.join(self.tmp, "done")
        self.stub_agentctl(script="#!/bin/sh\n/bin/sleep 30\ntouch " + done + "\n")
        old = task_run.HARNESS_ASK_LIMIT
        task_run.HARNESS_ASK_LIMIT = 0.2
        self.addCleanup(setattr, task_run, "HARNESS_ASK_LIMIT", old)
        err = io.StringIO()
        with unittest.mock.patch("sys.stderr", err):
            opts = task_run.parse_args(["DK-1", "-C", self.tmp])
        self.assertFalse(os.path.exists(done),
                         "разбор дождался конца зависшего agentctl, срока зова нет")
        self.assertEqual(opts["client"], ["claude", "--permission-mode", "auto"])
        self.assertIn("agentctl harness --json", err.getvalue())


class StopTailsTest(unittest.TestCase):
    """Хвосты долга при стопе конвейера (DK-1317). Стоп смотрит только на
    статус задачи и для закрытой молчалив, а фоновая команда, живой субагент и
    отложенная реплика умирают вместе с окном без записи и уведомления. Каждый
    хвост обязан получить и то, и другое, и гаснуть вслух."""

    @classmethod
    def setUpClass(cls):
        cls.bin = tempfile.mkdtemp(prefix="task-run-tail-bin-")
        src = os.path.normpath(os.path.join(HERE, "..", "..", "..", "tools", "taskctl"))
        # GOWORK снимается тем же порядком, каким его снимает сборка agentctl
        # выше: чужой go.work выше по дереву (например, ~/go.work) не видит
        # модуля утилиты и валит сборку прямо на стенде.
        subprocess.run(["go", "build", "-o", os.path.join(cls.bin, "taskctl"), "."],
                       cwd=src, env=dict(os.environ, GOWORK="off"), check=True)

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.bin, ignore_errors=True)

    def setUp(self):
        old_path = os.environ.get("PATH", "")
        os.environ["PATH"] = self.bin + os.pathsep + old_path
        self.addCleanup(os.environ.__setitem__, "PATH", old_path)
        self.root = tempfile.mkdtemp(prefix="task-run-tails-")
        os.makedirs(os.path.join(self.root, ".devkit"))
        self.addCleanup(shutil.rmtree, self.root, True)
        os.environ[task_run.AGENTS_ENV] = self.root
        self.addCleanup(os.environ.pop, task_run.AGENTS_ENV, None)
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))
        self.pipe.sid = SID
        self.pipe.shout = unittest.mock.Mock()
        self.task_file()
        with open(os.path.join(self.root, "docs", "TASKS.md"), "w", encoding="utf-8") as f:
            f.write("# Доска стенда\n")

    def test_locked_guard_blocks_launch_and_continuation(self):
        path = self.task_file()
        with open(path, "w", encoding="utf-8") as f:
            f.write("# DK-1\nзащита: locked\n")
        marker = os.path.join(self.root, "cloud-starts")
        fake = os.path.join(self.root, "fake-cloud")
        write_stub(fake, "#!/bin/sh\necho started >> " + marker + "\n")
        self.pipe.client = [fake]
        for call in (lambda: self.pipe.raise_head("разобрать"),
                     lambda: self.pipe.run_pass("разобрать"),
                     lambda: self.pipe.send_order("продолжай")):
            with unittest.mock.patch("sys.stderr", new_callable=io.StringIO):
                with self.assertRaises(SystemExit):
                    call()
            self.assertFalse(os.path.exists(marker), "облачный клиент запущен")

    def test_stale_worktree_cannot_launch_private_main(self):
        def git(*args):
            p = subprocess.run(["git", "-C", self.root, "-c", "user.name=stand",
                                "-c", "user.email=stand@example.invalid", *args],
                               capture_output=True, text=True)
            self.assertEqual(p.returncode, 0, p.stderr)
        git("init", "-q")
        git("add", "docs")
        git("commit", "-qm", "fixture")
        tree = os.path.join(self.root, "linked")
        git("worktree", "add", "-qb", "fixture-tree", tree)
        with open(self.task_file(), "w", encoding="utf-8") as f:
            f.write("# DK-1\nзащита: locked\n")
        self.pipe.proj = tree
        marker = os.path.join(self.root, "cloud-starts")
        fake = os.path.join(self.root, "fake-cloud")
        write_stub(fake, "#!/bin/sh\necho started >> " + marker + "\n")
        self.pipe.client = [fake]
        for call in (lambda: self.pipe.raise_head("разобрать"),
                     lambda: self.pipe.run_pass("разобрать"),
                     lambda: self.pipe.send_order("продолжай")):
            with unittest.mock.patch("sys.stderr", new_callable=io.StringIO):
                with self.assertRaises(SystemExit):
                    call()
            self.assertFalse(os.path.exists(marker), "облачный клиент запущен")

    def registry(self, agents):
        with open(os.path.join(self.root, SID + ".json"), "w", encoding="utf-8") as f:
            json.dump({"session": SID, "updated": 0, "agents": agents}, f, ensure_ascii=False)

    def task_file(self):
        path = os.path.join(self.root, "docs", "tasks", "DK-1.md")
        os.makedirs(os.path.dirname(path), exist_ok=True)
        if not os.path.isfile(path):
            with open(path, "w", encoding="utf-8") as f:
                f.write("# DK-1\n\n## Ход работы\n\n- Постановка: черновик, 2026-10-10.\n")
        return path

    def task_body(self):
        with open(self.task_file(), encoding="utf-8") as f:
            return f.read()

    def test_running_shell_is_written_and_called(self):
        self.registry({"b1": {"type": "", "state": "running", "job": "shell",
                              "command": "shipctl merge DK-1"}})
        self.pipe.account_tails("задача закрыта")
        body = self.task_body()
        self.assertIn("- Хвост:", body, body)
        self.assertIn("shipctl merge DK-1", body, body)
        self.assertEqual(self.pipe.shout.call_count, 1, self.pipe.shout.call_args_list)
        self.assertEqual(self.pipe.shout.call_args[0][0], "run_tail")

    def test_live_subagent_is_written_and_called(self):
        self.registry({"a1": {"type": "exec-high", "state": "running", "job": "subagent"}})
        self.pipe.account_tails("задача закрыта")
        body = self.task_body()
        self.assertIn("- Хвост:", body, body)
        self.assertIn("exec-high", body, body)
        self.assertEqual(self.pipe.shout.call_count, 1, self.pipe.shout.call_args_list)

    def test_lying_reply_is_written_and_called(self):
        self.reply("продолжай работу")
        self.pipe.account_tails("задача закрыта")
        body = self.task_body()
        self.assertIn("- Хвост:", body, body)
        self.assertIn("продолжай работу", body, body)
        self.assertEqual(self.pipe.shout.call_count, 1, self.pipe.shout.call_args_list)

    def test_every_tail_is_written(self):
        self.registry({
            "a1": {"type": "exec-high", "state": "running", "job": "subagent"},
            "b1": {"type": "", "state": "running", "job": "shell",
                   "command": "git push origin dk-1"},
        })
        self.reply("продолжай работу")
        self.pipe.account_tails("задача закрыта")
        body = self.task_body()
        self.assertEqual(body.count("- Хвост:"), 3, body)
        self.assertEqual(self.pipe.shout.call_count, 3, self.pipe.shout.call_args_list)

    def test_no_tails_writes_nothing(self):
        self.pipe.account_tails("задача закрыта")
        self.assertNotIn("- Хвост:", self.task_body())
        self.assertEqual(self.pipe.shout.call_count, 0)

    def test_quiet_stop_still_accounts_tails(self):
        # Штатный стоп закрытой задачи молчалив (loud=False), и молчал вместе с
        # ним и учёт хвостов: строка и уведомление о потере не уходили.
        self.registry({"b1": {"type": "", "state": "running", "job": "shell",
                              "command": "shipctl merge DK-1"}})
        self.pipe.shout = unittest.mock.Mock()
        with unittest.mock.patch.object(self.pipe, "drop_head"), \
                unittest.mock.patch.object(self.pipe, "log"), \
                unittest.mock.patch("sys.exit", side_effect=SystemExit) as gone:
            with self.assertRaises(SystemExit):
                self.pipe.stop(0, "архиве", "задача закрыта", loud=False)
        self.assertEqual(gone.call_count, 1)
        self.assertIn("- Хвост:", self.task_body())
        # Одно уведомление на хвост, стоп сам остаётся тихим.
        self.assertEqual(self.pipe.shout.call_count, 1, self.pipe.shout.call_args_list)
        self.assertEqual(self.pipe.shout.call_args[0][0], "run_tail")

    def test_stand_stop_with_live_tails(self):
        # Стенд, где стоп конвейера гасит фоновую команду, субагента и
        # отложенную реплику. Сценарий проверки, шаг 1.
        s = Stand(sect="in-progress", plan="хвосты и закрой", live=True, pause="0")
        self.addCleanup(s.drop)
        s.task_file()
        with open(os.path.join(s.root, "docs", "TASKS.md"), "w", encoding="utf-8") as f:
            f.write("# Доска стенда\n")
        s.reply("продолжай работу")
        got = s.run(extra={"DEVKIT_TEST_REAL_TASKCTL": os.path.join(self.bin, "taskctl")})
        self.assertEqual(got.returncode, 0, s.why(got))
        tails = s.tails()
        self.assertEqual(len(tails), 3, tails)
        joined = "\n".join(tails)
        self.assertIn("shipctl merge DK-1", joined)
        self.assertIn("exec-high", joined)
        self.assertIn("продолжай работу", joined)

    def reply(self, text):
        d = os.path.join(self.root, ".devkit", "chat")
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "task-DK-1.in"), "a", encoding="utf-8") as f:
            f.write("2026-10-10 12:00, из дашборда: %s\n" % text)


class OneEntryTest(unittest.TestCase):
    """Один заход на задачу (DK-1317). Ручной старт с субагентами замок не
    берёт, и конвейер поднимал вторую голову в том же дереве: на DK-1176 исход
    свела случайность. Строку с чужим заходом конвейер не поднимает."""

    def setUp(self):
        # «работа|закрой»: первый проход ведёт строку, второй закрывает.
        # Отказ по чужому заходу уходит раньше первого заказа, а исход
        # «чужого нет» обязан доезжать до штатного стопа.
        self.stand = Stand(sect="in-progress", plan="работа|закрой")
        self.addCleanup(self.stand.drop)

    def test_foreign_subagent_stops_with_busy(self):
        self.stand.foreign()
        got = self.stand.run()
        self.assertEqual(got.returncode, 3, got.stderr)
        self.assertIn("чужой заход", got.stderr)
        self.assertEqual(self.stand.orders(), [], "голова поднята поверх чужого захода")

    def test_foreign_shell_stops_with_busy(self):
        self.stand.foreign(agents={
            "b1": {"type": "", "description": "слияние", "job": "shell",
                   "command": "shipctl merge DK-1", "output": "",
                   "started": time.time(), "done": 0, "state": "running",
                   "told": False}})
        got = self.stand.run()
        self.assertEqual(got.returncode, 3, got.stderr)
        self.assertEqual(self.stand.orders(), [], "голова поднята поверх чужой команды")

    def test_foreign_work_on_another_task_is_ignored(self):
        self.stand.foreign(agents={
            "a1": {"type": "exec-high", "description": "работа DK-2",
                   "output": "", "started": time.time(), "done": 0,
                   "state": "running", "told": False, "job": "subagent"}})
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertTrue(self.stand.orders(), s_orders(self.stand))

    def test_finished_foreign_work_is_ignored(self):
        self.stand.foreign(agents={
            "a1": {"type": "exec-high", "description": "работа DK-1",
                   "output": "", "started": time.time(), "done": time.time(),
                   "state": "done", "told": True, "job": "subagent"}})
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertTrue(self.stand.orders(), s_orders(self.stand))

    def test_stale_foreign_work_is_ignored(self):
        # После ребута или kill -9 файл реестра остаётся с state=running.
        # Протухшая запись это не живой чужой заход (DK-1317).
        stale = time.time() - 25 * 3600
        self.stand.foreign(agents={
            "a1": {"type": "exec-high", "description": "работа DK-1",
                   "output": "", "started": stale, "done": 0,
                   "state": "running", "told": False, "job": "subagent"}})
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertTrue(self.stand.orders(), s_orders(self.stand))

    def test_foreign_reviewer_is_ignored(self):
        # Ревизия идёт в другом дереве и работой строки не считается:
        # правило «один заход» держит работы, которые строку двигают.
        self.stand.foreign(agents={
            "a1": {"type": "review-high", "description": "ревью DK-1",
                   "output": "", "started": time.time(), "done": 0,
                   "state": "running", "told": False, "job": "subagent"}})
        got = self.stand.run()
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertTrue(self.stand.orders(), s_orders(self.stand))


def s_orders(s):
    return "заказы: %s, журнал:\n%s" % (s.orders(), "\n".join(s.journal()))


class StopIncidentTest(unittest.TestCase):
    """Нештатная остановка конвейера пишет инцидент (DK-1415). Запись получает
    любая остановка работающей строки с кодом причины, а штатный стоп, служебная
    голова дежурного и проверяющего записей не дают: иначе дежурный плодил бы
    цепочку инцидентов о себе самом."""

    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="task-run-incidents-")
        os.makedirs(os.path.join(self.root, ".devkit"))
        self.addCleanup(shutil.rmtree, self.root, True)
        self.journal = os.path.join(self.root, "incidents.jsonl")
        os.environ["DEVKIT_INCIDENTS_LOG"] = self.journal
        self.addCleanup(os.environ.pop, "DEVKIT_INCIDENTS_LOG", None)
        os.environ[task_run.AGENTS_ENV] = self.root
        self.addCleanup(os.environ.pop, task_run.AGENTS_ENV, None)
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.root, "--", "claude"]))
        self.pipe.sid = SID
        self.pipe.shout = unittest.mock.Mock()
        self.pipe.drop_head = unittest.mock.Mock()
        self.pipe.say = unittest.mock.Mock()
        self.pipe.log = unittest.mock.Mock()

    def journal_records(self):
        if not os.path.isfile(self.journal):
            return []
        with open(self.journal, encoding="utf-8") as f:
            return [json.loads(ln) for ln in f if ln.strip()]

    def test_unplanned_stop_writes_incident(self):
        with self.assertRaises(SystemExit):
            self.pipe.stop(1, "ход", "живая голова вышла", kind=task_run.EXIT_REASON)
        recs = self.journal_records()
        self.assertEqual(len(recs), 1, recs)
        self.assertEqual(recs[0]["task"], "DK-1")
        self.assertEqual(recs[0]["reason"], task_run.EXIT_REASON)
        self.assertFalse(recs[0]["outcome"])

    def test_plain_stop_writes_nothing(self):
        with self.assertRaises(SystemExit):
            self.pipe.stop(0, "ход", "задача закрыта")
        self.assertEqual(self.journal_records(), [])

    def test_duty_head_writes_nothing(self):
        self.pipe.order = task_run.DUTY_ORDER + "DK-1: отказ конвейера"
        with self.assertRaises(SystemExit):
            self.pipe.stop(1, "ход", "воронка", kind=task_run.IDLE_REASON)
        self.assertEqual(self.journal_records(), [])

    def test_checker_head_writes_nothing(self):
        self.pipe.order = task_run.CHECK_ORDER + "DK-1"
        with self.assertRaises(SystemExit):
            self.pipe.stop(1, "ход", "воронка", kind=task_run.IDLE_REASON)
        self.assertEqual(self.journal_records(), [])

    def test_reason_codes_match_the_journal(self):
        """Оболочка и журнал живут в разных деревьях, а код причины обязан
        совпадать: по нему дежурный находит запись и сводка считает
        остановки, и расхождение молчало бы до первого живого сбоя."""
        spec = importlib.util.spec_from_file_location(
            "journal", os.path.join(task_run.HOOKS, "incidents.py"))
        journal = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(journal)
        for own, shared in ((task_run.IDLE_REASON, journal.IDLE_RUNS),
                            (task_run.PASSES_REASON, journal.PASSES_OUT),
                            (task_run.EXIT_REASON, journal.HEAD_EXIT),
                            (task_run.ORDER_REASON, journal.ORDER_LOST),
                            (task_run.SILENT_REASON, journal.HEAD_SILENT),
                            (task_run.BROKEN_REASON, journal.BROKEN)):
            self.assertEqual(own, shared)




class TestCheckHandoff(WaitStand):
    told = "DK-1 в check\n  код слит, вид agent, без отметки smoke\n"

    def prepared(self):
        p = self.pipe()
        p.sid = SID
        p.show = lambda: self.told
        p.busy = lambda: []
        p.shells = lambda: []
        p.hand_over = unittest.mock.Mock(side_effect=SystemExit(0))
        return p

    def test_agent_author_hands_over_before_another_pass(self):
        p = self.prepared()
        self.assertTrue(p.hands_over(self.told, "check"))
        p.order = task_run.CHECK_ORDER + "DK-1"
        self.assertFalse(p.hands_over(self.told, "check"))

    def test_handoff_preserves_active_subwork_and_unknown_live_identity(self):
        p = self.prepared()
        for busy, shells in [(["exec"], []), ([], ["test"] )]:
            p.busy, p.shells = lambda: busy, lambda: shells
            self.assertFalse(p.hands_over(self.told, "check"))
        p.busy, p.shells = lambda: [], lambda: []
        p.head, p.sid = object(), ""
        self.assertFalse(p.hands_over(self.told, "check"))
        self.assertFalse(p.hands_over("DK-1 в check", "check"))

    def test_turn_wait_hands_over_without_a_finished_mark(self):
        p = self.prepared()
        p.notes, p.marks = lambda: [], lambda: []
        p.head_alive = unittest.mock.Mock(side_effect=[True, False])
        with self.assertRaises(SystemExit):
            p.wait_turn(1)
        p.hand_over.assert_called_once_with("check")

    def test_event_wait_hands_over_before_waiting_for_own_smoke(self):
        p = self.prepared()
        p.wait_done = unittest.mock.Mock(return_value=True)
        with self.assertRaises(SystemExit):
            p.hold({"kind": task_run.WAIT_CLOSED, "until": "2099-01-01T00:00:00"})
        p.hand_over.assert_called_once_with("check")
        p.wait_done.assert_not_called()

    def test_startup_without_turn_is_reported_once_without_stopping_client(self):
        p = self.prepared()
        p.show = lambda: "DK-1 в in-progress"
        p.notes, p.marks = lambda: [], lambda: []
        p.head_alive = unittest.mock.Mock(side_effect=[True, False])
        p.shout, p.drop_head = unittest.mock.Mock(), unittest.mock.Mock()
        p.say, p.log = unittest.mock.Mock(), unittest.mock.Mock()
        # Голова умирает раньше срока второго окна: проверяется сам зов, один
        # на проход, а снятие окна по истечению срока живой стенд уже показал
        # (test_startup_window_is_taken_down).
        with unittest.mock.patch.dict(os.environ, {"DEVKIT_TASK_STARTUP": "0"}):
            with unittest.mock.patch.object(task_run.time, "sleep"):
                self.assertEqual(p.wait_turn(1), "")
        p.shout.assert_called_once()
        self.assertIn("доверия", p.shout.call_args.args[2])
        p.drop_head.assert_not_called()


class TestStartupRecovery(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="task-start-recovery-")
        self.addCleanup(self.tmp.cleanup)
        self.env = unittest.mock.patch.dict(os.environ, {
            "HOME": self.tmp.name, "DEVKIT_TASK_HEAD_SESSION": SID,
            "DEVKIT_TASK_HEAD_SESSION_ARGS": json.dumps(["--session-id", "{session}"]),
        })
        self.env.start()
        self.addCleanup(self.env.stop)
        self.pipe = task_run.Pipeline(task_run.parse_args(
            ["DK-1", "-C", self.tmp.name, "--", "client", "--session-id", SID]))
        self.pipe.sid = SID
        self.pipe.say = self.pipe.log = self.pipe.incident = unittest.mock.Mock()

    def tail(self):
        path = self.pipe.rotate_tail()
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write("сохранённый результат и следующий шаг\n")
        return path

    def rotate(self, sid=SID2):
        self.tail()
        self.pipe.rotate_ask = time.time() - 1
        self.pipe.drop_head = unittest.mock.Mock()
        self.pipe.raise_head = unittest.mock.Mock()
        self.pipe.wait_session = lambda: sid
        self.pipe.rotate_note = unittest.mock.Mock()
        return self.pipe.rotate()

    def test_fresh_codex_start_reads_rotation_tail(self):
        self.tail()
        args = task_run.parse_args(["DK-1", "-C", self.tmp.name,
                                    "--order", "Продолжай работу", "--", "client"])
        for recovery in ("", "1"):
            with self.subTest(recovery=recovery), unittest.mock.patch.dict(os.environ, {
                    "DEVKIT_APP_TASK_CHAT": SID, "DEVKIT_APP_TASK_RECOVER": recovery}):
                pipe = task_run.Pipeline(args)
                if recovery:
                    self.assertEqual(pipe.initial_order(), "Продолжай работу")
                else:
                    self.assertIn(pipe.rotate_tail(), pipe.initial_order())

    def test_rotation_replaces_only_profile_session(self):
        self.pipe.client += ["--name", SID]
        self.pipe.model = "test-model"
        self.rotate()
        self.assertNotEqual(self.pipe.client[2], SID)
        self.assertEqual(self.pipe.client[3:], ["--name", SID])
        self.assertIn("test-model", self.pipe.head_cmd("next"))

    def test_embedded_session_template(self):
        self.pipe.client = ["client", "--conversation=" + SID]
        self.pipe.session_template = json.dumps(["--conversation={session}"])
        self.rotate()
        self.assertNotEqual(self.pipe.client[1], "--conversation=" + SID)
        self.assertTrue(self.pipe.client[1].startswith("--conversation="))

    def test_dead_rotation_is_not_unnamed_live_client(self):
        self.pipe.head = unittest.mock.Mock()
        self.pipe.head.poll.return_value = 17
        with self.assertRaises(SystemExit) as got:
            self.rotate(sid="")
        self.assertEqual(got.exception.code, 17)
        self.pipe.rotate_note.assert_not_called()
        self.assertTrue(os.path.exists(self.pipe.rotate_tail()))
        with open(self.pipe.startup_log(), encoding="utf-8") as f:
            self.assertIn("17", f.read())

    def test_restarted_live_head_receives_tail(self):
        path = self.tail()
        self.pipe.preflight = lambda: "in-progress"
        self.pipe.raise_head = unittest.mock.Mock(side_effect=SystemExit(0))
        with self.assertRaises(SystemExit):
            self.pipe.run_live()
        self.assertIn(path, self.pipe.raise_head.call_args.args[0])
        self.assertTrue(os.path.isfile(path))

    def test_guard_refusal_is_durable_and_does_not_launch(self):
        self.pipe.main_root = lambda: self.tmp.name
        refused = subprocess.CompletedProcess([], 2, "", 'неизвестная команда "guard"')
        with unittest.mock.patch.object(task_run.subprocess, "run", return_value=refused), \
                unittest.mock.patch.object(task_run.subprocess, "Popen") as launch:
            with self.assertRaises(SystemExit):
                self.pipe.raise_head("next")
        launch.assert_not_called()
        self.pipe.incident.assert_called()
        path = self.pipe.startup_log()
        with open(path, encoding="utf-8") as f:
            self.assertIn('неизвестная команда "guard"', f.read())
        self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)

    def test_ui_refusal_stops_launch_and_next_work_order(self):
        for entry in ("launch", "next-order"):
            with self.subTest(entry=entry):
                refused = subprocess.CompletedProcess([], 1, "", "DK-1 (not-ready, material-changed)")
                self.pipe.guard_material = unittest.mock.Mock()
                with unittest.mock.patch.object(task_run.subprocess, "run", return_value=refused) as run, \
                        unittest.mock.patch.object(task_run.subprocess, "Popen") as launch:
                    with self.assertRaises(SystemExit):
                        if entry == "launch":
                            self.pipe.raise_head("next")
                        else:
                            self.pipe.send_order("Продолжай выполнение DK-1")
                launch.assert_not_called()
                self.assertEqual(run.call_count, 1)
                self.assertEqual(run.call_args.args[0], ["taskctl", "ui", "check", "DK-1", "--work"])

    def test_first_classification_delivers_preparation_only(self):
        self.pipe.guard_material = unittest.mock.Mock()
        self.pipe.ui_mode = "prepare"
        self.pipe.app_task_chat = SID
        refused = subprocess.CompletedProcess([], 1, "", "classification-required")
        passed = subprocess.CompletedProcess([], 0, "", "")
        with unittest.mock.patch.object(task_run.subprocess, "run",
                                        side_effect=[passed, refused]) as run, \
                unittest.mock.patch.object(task_run.subprocess, "Popen") as launch:
            self.pipe.raise_head("Выполни DK-1", first=True)
            cmd, = launch.call_args.args
            order = cmd[-1]
            self.assertTrue(order.startswith("Перед выполнением заказа классифицируй задачу DK-1"))
            self.assertIn("taskctl ui set DK-1", order)
            self.assertIn("taskctl ui check DK-1 --work", order)
            self.assertNotIn("Выполни DK-1", order)
            self.assertEqual(launch.call_args.kwargs["env"]["DEVKIT_APP_TASK_UI_MODE"], "prepare")
            with self.assertRaises(SystemExit):
                self.pipe.send_order("Продолжай выполнение DK-1")
            launch.assert_called_once()
        self.assertEqual([call.args[0][-1] for call in run.call_args_list],
                         ["--prepare", "--work"])

    def test_preparation_does_not_launch_while_current_snapshot_is_waiting(self):
        self.pipe.guard_material = unittest.mock.Mock()
        self.pipe.ui_mode = "prepare"
        refused = subprocess.CompletedProcess([], 1, "", "DK-1 (not-ready, ui-waiting)")
        with unittest.mock.patch.object(task_run.subprocess, "run", return_value=refused), \
                unittest.mock.patch.object(task_run.subprocess, "Popen") as launch:
            with self.assertRaises(SystemExit):
                self.pipe.run_pass("Выполни DK-1", first=True)
        launch.assert_not_called()
        with open(self.pipe.startup_log(), encoding="utf-8") as f:
            self.assertIn("ui-waiting", f.read())

    def test_saved_order_waits_for_all_gates_and_starts_as_separate_turn(self):
        store = task_run.recovery_state()
        home = self.tmp.name
        original = "Выполни DK-1\n\nРеплика человека:\nИсходная формулировка"
        with store.locked(home, home, "DK-1", create=True) as state:
            state["uiOrder"] = original
            store.save(home, home, "DK-1", state)
        self.pipe.pending_ui = True
        self.pipe.reply_once = True
        self.pipe.order = "Поздняя реплика"
        self.pipe.app_task_chat = SID
        self.pipe.load_ui_order()
        self.pipe.open_ask = lambda: ""
        self.assertEqual(self.pipe.ui_mode, "reply")
        self.assertNotIn(original, self.pipe.launch_order(self.pipe.order, {}))
        self.pipe.stop = unittest.mock.Mock(side_effect=SystemExit(1))
        ok = subprocess.CompletedProcess([], 0, "", "")
        blocked = subprocess.CompletedProcess([], 1, "", "DK-1 держит DK-2")
        with unittest.mock.patch.object(task_run.subprocess, "run", side_effect=[ok, blocked]):
            with self.assertRaises(SystemExit):
                self.pipe.resume_ui("backlog")
        self.assertIn("DK-2", self.pipe.stop.call_args.args[2])
        self.assertEqual(store.read(home, home, "DK-1")["uiOrder"], original)
        with unittest.mock.patch.object(task_run.subprocess, "run", return_value=ok) as run:
            self.pipe.resume_ui("backlog")
            env = {}
            self.assertEqual(self.pipe.launch_order(self.pipe.order, env), original)
            self.assertEqual(env["DEVKIT_APP_TASK_UI_MODE"], "resume")
            self.assertEqual(run.call_args_list[1].args[0], [
                "taskctl", "move", "DK-1", "in-progress", "--dry-run"])

    def test_saved_order_survives_client_exit_before_confirmation(self):
        for live in (False, True):
            with self.subTest(live=live):
                self.pipe.ui_mode = "resume"
                self.pipe.ui_order = "Выполни DK-1"
                self.pipe.preflight = lambda **_: "backlog"
                self.pipe.resume_ui = unittest.mock.Mock()
                self.pipe.show = lambda: "DK-1 в backlog"
                self.pipe.stop = unittest.mock.Mock(side_effect=SystemExit(1))
                self.pipe.local_ui_delivery = unittest.mock.Mock()
                if live:
                    self.pipe.raise_head = unittest.mock.Mock()
                    self.pipe.wait_session = lambda: SID
                    self.pipe.wait_turn = lambda _: ""
                    go = self.pipe.run_live
                else:
                    self.pipe.app_task_chat = ""
                    self.pipe.run_pass = unittest.mock.Mock(return_value=(2, 0))
                    go = self.pipe.run_passes
                with self.assertRaises(SystemExit):
                    go()
                self.pipe.local_ui_delivery.assert_not_called()
                self.assertIn("заказ сохранён", self.pipe.stop.call_args.args[2])

    def test_saved_order_local_delivery_persists_until_confirmation(self):
        store = task_run.recovery_state()
        home = self.tmp.name
        self.pipe.pending_ui = True
        self.pipe.app_task_chat = ""
        self.pipe.run_id = "runtime-1"
        with store.locked(home, home, "DK-1", create=True) as state:
            state["uiOrder"] = "Выполни DK-1"
            store.save(home, home, "DK-1", state)
        self.pipe.load_ui_order()
        self.pipe.local_ui_delivery("reserve")
        saved = store.read(home, home, "DK-1")
        self.assertEqual(saved["uiOrder"], "Выполни DK-1")
        self.assertEqual(saved["uiDelivery"], {"localRun": "runtime-1"})
        with self.assertRaises(SystemExit):
            self.pipe.load_ui_order()
        self.pipe.local_ui_delivery("consume")
        saved = store.read(home, home, "DK-1")
        self.assertNotIn("uiOrder", saved)
        self.assertNotIn("uiDelivery", saved)

    def test_saved_order_requires_its_own_started_turn(self):
        self.pipe.ui_mode = "resume"
        self.pipe.ui_order = "Выполни DK-1"
        self.pipe.notes = lambda: []
        digest = task_run.hashlib.sha256(self.pipe.ui_order.encode()).hexdigest()
        for why, confirmed in (("-", False), ("ui-order=" + digest, True)):
            self.pipe.marks = lambda: [
                (task_run.TURN_STARTED, why, 0), ("кончен", "-", 1),
            ]
            self.assertEqual(self.pipe.wait_turn(1), "кончен")
            self.assertEqual(self.pipe.ui_turn_confirmed, confirmed)

    def test_saved_order_reserves_before_first_tmux_write(self):
        self.pipe.ui_mode = "resume"
        self.pipe.guard_material = unittest.mock.Mock()
        self.pipe.guard_work = unittest.mock.Mock()
        events = []
        self.pipe.local_ui_delivery = events.append

        def tmux(args, **kwargs):
            events.append(args[-1])
            return subprocess.CompletedProcess(args, 0, "", "")

        with unittest.mock.patch.object(task_run.subprocess, "run", side_effect=tmux):
            self.assertTrue(self.pipe.send_order("Выполни DK-1"))
        self.assertEqual(events, ["reserve", "Выполни DK-1", "Enter"])

    def test_dead_initial_client_keeps_terminal_output(self):
        self.pipe.preflight = lambda: "in-progress"
        self.pipe.raise_head = unittest.mock.Mock()
        self.pipe.wait_session = lambda: ""
        self.pipe.head = unittest.mock.Mock()
        self.pipe.head.poll.return_value = 23
        self.pipe.name = "task-DK-1"
        pane = subprocess.CompletedProcess([], 0, "CLIENT_START_ERROR\n", "")
        with unittest.mock.patch.object(task_run.subprocess, "run", return_value=pane):
            with self.assertRaises(SystemExit) as got:
                self.pipe.run_live()
        self.assertEqual(got.exception.code, 23)
        with open(self.pipe.startup_log(), encoding="utf-8") as f:
            self.assertIn("CLIENT_START_ERROR", f.read())


class AppTurnClientTests(unittest.TestCase):
    def test_bridge_returns_main_turn_result_and_preserves_order(self):
        stream = io.StringIO('{"code": 2, "error": "клиент отказал"}\n')
        sock = unittest.mock.MagicMock()
        channel = unittest.mock.MagicMock()
        sock.__enter__.return_value = channel
        channel.makefile.return_value = stream
        sent = []
        stream.write = lambda data: sent.append(data)
        with unittest.mock.patch("socket.socket", return_value=sock), unittest.mock.patch("sys.stderr", new=io.StringIO()) as stderr:
            code = task_run.app_turn_client(["/tmp/turn", "secret", "-p", "заказ\nвторой строкой"])
        self.assertEqual(code, 2)
        self.assertEqual(json.loads(sent[0]), {"token": "secret", "order": "заказ\nвторой строкой"})
        channel.connect.assert_called_once_with("/tmp/turn")
        self.assertIn("клиент отказал", stderr.getvalue())

    def test_bridge_rejects_cli_shape_before_connecting(self):
        with unittest.mock.patch("socket.socket") as sock, unittest.mock.patch("sys.stderr", new=io.StringIO()):
            with self.assertRaises(SystemExit):
                task_run.app_turn_client(["/tmp/turn", "secret", "заказ"])
        sock.assert_not_called()


if __name__ == "__main__":
    unittest.main(verbosity=0)


class TestRecoveryOwnership(unittest.TestCase):
    def setUp(self):
        import taskstate
        self.state_module = taskstate
        self.stand = Stand(sect="архиве")
        self.addCleanup(self.stand.drop)
        self.path = taskstate.path(self.stand.root, self.stand.root, "DK-1")
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self.path.with_suffix(".json.lock").touch()
        self.attempt = "RV-" + "3" * 32
        self.data = {"version":1,"root":os.path.realpath(self.stand.root), "task":"DK-1", "stopped":False,
                     "run":{"id":"owned-run", "harness":"glm-code-2", "model":"glm-5.3", "pid":0,"attempt":self.attempt}}
        self.save()

    def save(self):
        self.path.write_text(json.dumps(self.data))

    def test_native_run_is_acknowledged_before_board(self):
        result = self.stand.run(extra={"DEVKIT_TASK_RUN_ID":"owned-run"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertGreater(json.loads(self.path.read_text())["run"]["pid"], 0)

    def test_handoff_first_client_exec_failure_keeps_retryable_launch(self):
        owner = os.getpid()
        self.data["run"].update(pid=owner, handoff="work-one", handoffPending=True)
        self.data["handoff"] = {"work": "work-one", "kind": "разработка", "round": 1,
                                "harness": "glm-code-2", "returned": {}, "run": "owned-run"}
        self.save()
        devhome = os.path.join(self.stand.root, ".devkit")
        lock = os.path.join(devhome, "task-DK-1.lock")
        os.makedirs(lock)
        with open(os.path.join(lock, "pid"), "w", encoding="utf-8") as stream:
            stream.write(str(owner))
        with unittest.mock.patch.dict(os.environ, {"HOME": self.stand.root,
                "DEVKIT_TASK_RUN_ID": "owned-run"}), unittest.mock.patch.object(task_run, "HOME_DIR", devhome):
            pipe = task_run.Pipeline(task_run.parse_args(
                ["DK-1", "-C", self.stand.root, "--order", "Работай", "--", "claude"]))
            pipe.guard_work = unittest.mock.Mock()
            pipe.lock = lock
            pipe.handoff_pass = True
            env = dict(os.environ)
            missing = os.path.join(self.stand.root, "removed-client")
            with self.assertRaises(FileNotFoundError):
                process = pipe.launch_client([missing], env)
                process.wait(timeout=5)
            self.assertTrue(json.loads(self.path.read_text())["run"]["handoffPending"])
            process = pipe.launch_client([sys.executable, "-c", "pass"], env)
            self.assertEqual(process.wait(timeout=5), 0)
            self.assertNotIn("handoffPending", json.loads(self.path.read_text())["run"])
            self.save()
            pipe.handoff_pass = True
            state = task_run.recovery_state()
            with unittest.mock.patch.object(task_run, "recovery_state", return_value=state), \
                    unittest.mock.patch.object(state, "_sync_directory", side_effect=OSError("отказ синхронизации")):
                process = pipe.launch_client([sys.executable, "-c", "pass"], env)
            self.assertEqual(process.wait(timeout=5), 0)
            self.assertNotIn("handoffPending", json.loads(self.path.read_text())["run"])

    def test_stopped_or_wrong_run_does_not_start_client(self):
        for stopped, ident in ((True,"owned-run"), (False,"different-run")):
            self.data["stopped"] = stopped
            self.save()
            result = self.stand.run(extra={"DEVKIT_TASK_RUN_ID":ident})
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(self.stand.orders(), [])
            self.assertEqual(json.loads(self.path.read_text())["run"]["pid"], 0)

    def test_new_tool_work_writes_correlated_proof(self):
        self.data["run"]["pid"] = os.getpid()
        self.save()
        directory = os.path.join(self.stand.root, ".devkit", "agents")
        os.makedirs(directory, exist_ok=True)
        sid = "new-session"
        with open(os.path.join(directory, sid+".json"), "w") as stream:
            json.dump({"agents":{"tool":{"state":"running", "job":"shell"}}}, stream)
        log = os.path.join(self.stand.root, ".devkit", "recovery.jsonl")
        with unittest.mock.patch.dict(os.environ, {"HOME":self.stand.root,
                "DEVKIT_TASK_RUN_ID":"owned-run", "DEVKIT_RECOVERY_ATTEMPT":self.attempt,
                "DEVKIT_RECOVERY_LOG":log}), unittest.mock.patch.object(task_run, "AGENTS_DIR", directory):
            pipe = task_run.Pipeline(task_run.parse_args(["DK-1","-C",self.stand.root,"--order","Работай","--","claude"]))
            pipe.sid = sid
            pipe.beat()
            proof = os.path.join(log+".proofs", self.attempt+".json")
            with open(proof) as stream:
                data = json.load(stream)
            self.assertEqual(data["run_id"], "owned-run")
            self.assertEqual(data["pid"], os.getpid())
            self.assertEqual(data["session"], sid)
            self.assertTrue(pipe.recovery_proved)

    def test_duty_head_does_not_write_recovery_proof(self):
        with unittest.mock.patch.dict(os.environ, {"HOME":self.stand.root,
                "DEVKIT_TASK_RUN_ID":"owned-run", "DEVKIT_RECOVERY_ATTEMPT":self.attempt}):
            pipe = task_run.Pipeline(task_run.parse_args(["DK-1","-C",self.stand.root,"--order","Работай","--","claude"]))
            pipe.sid = "new-session"
            pipe.duty = lambda: True
            pipe.running = lambda job: [{"state":"running"}]
            pipe.beat()
            self.assertFalse(pipe.recovery_proved)
            self.assertFalse(os.path.exists(os.path.join(self.stand.root,".devkit","recovery.jsonl.proofs")))
